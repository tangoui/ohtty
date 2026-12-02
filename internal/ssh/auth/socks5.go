// Derived from MinCode OSS, AGPL-3.0. See THIRD_PARTY.md.
package auth

import (
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"strconv"
	"time"

	"github.com/tangoui/ohtty/internal/i18n"
)

// SocksProxyConfig 为 SOCKS5 出站代理配置：SSH 的第一跳 TCP 连接先经该代理
// 建立，再在代理隧道内拨目标地址。用户名/密码遵循 RFC 1929，均为可选。
type SocksProxyConfig struct {
	Host     string
	Port     int
	Username string
	Password string
}

const (
	socksVersion     byte = 0x05
	socksAuthNone    byte = 0x00
	socksAuthUserPwd byte = 0x02
	socksAuthNoMatch byte = 0xFF

	socksCmdConnect byte = 0x01

	socksAtypIPv4   byte = 0x01
	socksAtypDomain byte = 0x03
	socksAtypIPv6   byte = 0x04

	socksUserAuthVersion byte = 0x01
)

// socksReplyKeys 为 RFC 1928 应答码对应的文案键。
var socksReplyKeys = map[byte]string{
	0x01: "backend.socksReplyGeneralFailure",
	0x02: "backend.socksReplyRulesetDenied",
	0x03: "backend.socksReplyNetworkUnreachable",
	0x04: "backend.socksReplyHostUnreachable",
	0x05: "backend.socksReplyConnectionRefused",
	0x06: "backend.socksReplyTTLExpired",
	0x07: "backend.socksReplyCommandUnsupported",
	0x08: "backend.socksReplyAddressUnsupported",
}

// Enabled 判断配置是否构成可用代理：host 非空且端口合法。
func (c SocksProxyConfig) Enabled() bool {
	return c.Host != "" && c.Port > 0 && c.Port <= 65535
}

// Addr 返回代理的拨号地址。
func (c SocksProxyConfig) Addr() string {
	return net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
}

// Validate 在 Go 边界校验代理配置；错误信息不包含用户名/密码。
func (c SocksProxyConfig) Validate() error {
	if c.Host == "" {
		return i18n.NewError("backend.socksAddressRequired")
	}
	if c.Port <= 0 || c.Port > 65535 {
		return i18n.NewError("backend.socksPortInvalid", "port", c.Port)
	}
	if len(c.Username) > 255 || len(c.Password) > 255 {
		return i18n.NewError("backend.socksCredentialsTooLong")
	}
	return nil
}

// DialThroughSocks 经 SOCKS5 代理建立到 targetAddr 的 TCP 连接。
// timeout 同时约束 TCP 拨号与 SOCKS 握手；握手成功后清除 deadline，
// 与 openTerminalSSHClient 对 SSH 握手的 deadline 管理模式保持一致。
func DialThroughSocks(proxy SocksProxyConfig, targetAddr string, timeout time.Duration) (net.Conn, error) {
	if err := proxy.Validate(); err != nil {
		return nil, err
	}
	conn, err := net.DialTimeout("tcp", proxy.Addr(), timeout)
	if err != nil {
		return nil, i18n.WrapError(err, "backend.socksConnectFailed", "address", proxy.Addr(), "error", err)
	}
	if timeout > 0 {
		_ = conn.SetDeadline(time.Now().Add(timeout))
	}
	if err := socksHandshake(conn, proxy, targetAddr); err != nil {
		_ = conn.Close()
		return nil, i18n.WrapError(err, "backend.socksConnectFailed", "address", proxy.Addr(), "error", err)
	}
	_ = conn.SetDeadline(time.Time{})
	return conn, nil
}

func socksHandshake(conn net.Conn, proxy SocksProxyConfig, targetAddr string) error {
	if err := socksNegotiateMethod(conn, proxy); err != nil {
		return err
	}
	if err := socksSendConnect(conn, targetAddr); err != nil {
		return err
	}
	return socksReadReply(conn)
}

// socksNegotiateMethod 发送 greeting 并按服务端选择完成认证协商。
// 配置了用户名时提供 RFC 1929 与无认证两种方法，否则仅提供无认证。
func socksNegotiateMethod(conn net.Conn, proxy SocksProxyConfig) error {
	methods := []byte{socksAuthNone}
	if proxy.Username != "" {
		methods = append(methods, socksAuthUserPwd)
	}
	greeting := make([]byte, 0, 2+len(methods))
	greeting = append(greeting, socksVersion, byte(len(methods)))
	greeting = append(greeting, methods...)
	if _, err := conn.Write(greeting); err != nil {
		return i18n.WrapError(err, "backend.socksNegotiationWriteFailed", "error", err)
	}
	head := make([]byte, 2)
	if _, err := io.ReadFull(conn, head); err != nil {
		return i18n.WrapError(err, "backend.socksNegotiationReadFailed", "error", err)
	}
	if head[0] != socksVersion {
		return i18n.NewError("backend.socksVersionInvalid", "version", fmt.Sprintf("%#x", head[0]))
	}
	switch head[1] {
	case socksAuthNone:
		return nil
	case socksAuthUserPwd:
		return socksUserPassAuth(conn, proxy.Username, proxy.Password)
	case socksAuthNoMatch:
		if proxy.Username != "" {
			return i18n.NewError("backend.socksNoMatchingAuth")
		}
		return i18n.NewError("backend.socksCredentialsRequired")
	default:
		return i18n.NewError("backend.socksAuthMethodUnsupported", "method", fmt.Sprintf("%#x", head[1]))
	}
}

// socksUserPassAuth 执行 RFC 1929 用户名/密码子协商。
func socksUserPassAuth(conn net.Conn, username, password string) error {
	buf := make([]byte, 0, 3+len(username)+len(password))
	buf = append(buf, socksUserAuthVersion, byte(len(username)))
	buf = append(buf, username...)
	buf = append(buf, byte(len(password)))
	buf = append(buf, password...)
	if _, err := conn.Write(buf); err != nil {
		return i18n.WrapError(err, "backend.socksAuthWriteFailed", "error", err)
	}
	reply := make([]byte, 2)
	if _, err := io.ReadFull(conn, reply); err != nil {
		return i18n.WrapError(err, "backend.socksAuthReadFailed", "error", err)
	}
	if reply[1] != 0x00 {
		return i18n.NewError("backend.socksAuthRejected")
	}
	return nil
}

// socksSendConnect 发送 CONNECT 请求；按目标 host 自动选择
// IPv4/域名/IPv6 地址类型。
func socksSendConnect(conn net.Conn, targetAddr string) error {
	host, portStr, err := net.SplitHostPort(targetAddr)
	if err != nil {
		return i18n.WrapError(err, "backend.socksTargetAddressInvalid", "error", err)
	}
	port, err := strconv.ParseUint(portStr, 10, 16)
	if err != nil {
		return i18n.WrapError(err, "backend.socksTargetPortInvalid", "error", err)
	}
	req := []byte{socksVersion, socksCmdConnect, 0x00}
	if ip := net.ParseIP(host); ip != nil {
		if v4 := ip.To4(); v4 != nil {
			req = append(req, socksAtypIPv4)
			req = append(req, v4...)
		} else {
			req = append(req, socksAtypIPv6)
			req = append(req, ip.To16()...)
		}
	} else {
		if len(host) > 255 {
			return i18n.NewError("backend.socksTargetNameTooLong")
		}
		req = append(req, socksAtypDomain, byte(len(host)))
		req = append(req, host...)
	}
	var portBytes [2]byte
	binary.BigEndian.PutUint16(portBytes[:], uint16(port))
	req = append(req, portBytes[:]...)
	if _, err := conn.Write(req); err != nil {
		return i18n.WrapError(err, "backend.socksConnectWriteFailed", "error", err)
	}
	return nil
}

// socksReadReply 解析 CONNECT 应答并丢弃绑定地址；应答码非 0 时返回错误。
func socksReadReply(conn net.Conn) error {
	head := make([]byte, 4)
	if _, err := io.ReadFull(conn, head); err != nil {
		return i18n.WrapError(err, "backend.socksReplyReadFailed", "error", err)
	}
	if head[0] != socksVersion {
		return i18n.NewError("backend.socksReplyVersionInvalid", "version", fmt.Sprintf("%#x", head[0]))
	}
	if head[1] != 0x00 {
		key, ok := socksReplyKeys[head[1]]
		if !ok {
			key = "backend.socksReplyUnknown"
		}
		return i18n.NewError("backend.socksConnectRejected", "code", fmt.Sprintf("%#x", head[1]), "reason", i18n.NewError(key))
	}
	var skip int
	switch head[3] {
	case socksAtypIPv4:
		skip = 4
	case socksAtypIPv6:
		skip = 16
	case socksAtypDomain:
		lenByte := make([]byte, 1)
		if _, err := io.ReadFull(conn, lenByte); err != nil {
			return i18n.WrapError(err, "backend.socksReplyReadFailed", "error", err)
		}
		skip = int(lenByte[0])
	default:
		return i18n.NewError("backend.socksReplyAddressTypeUnsupported", "type", fmt.Sprintf("%#x", head[3]))
	}
	if _, err := io.ReadFull(conn, make([]byte, skip+2)); err != nil {
		return i18n.WrapError(err, "backend.socksReplyReadFailed", "error", err)
	}
	return nil
}
