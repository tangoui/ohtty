# Third-party code

The SSH terminal implementation incorporates code from MinCode OSS, revision
`5c6d22b2c40672fc4681338958ab27ac13c4ccf2`, under the
GNU Affero General Public License version 3. The repository's LICENSE contains
the license terms.

| ohssh location | MinCode OSS source |
| --- | --- |
| `internal/ssh/auth/{algorithms,private_key,socks5}.go` | `backend/sshauth/` corresponding files |
| `internal/ssh/auth/known_hosts.go` | `backend/sshauth/known_hosts_management.go` |
| `internal/ssh/config/openssh.go` | `backend/sshmanager/manager.go` |
| `internal/ssh/transport/dial.go` | `backend/terminal/ssh_auth.go`, `backend/sshauth/known_hosts.go` |
| `internal/ssh/transport/{shell,totp}.go` | `backend/terminal/ssh_initialization.go`, `backend/terminal/totp.go` |
| `internal/ssh/transport/tools.go` (SFTP) | `backend/sftp/{remote_client,session_file,transfers}.go` |
| `internal/ssh/transport/{forward,socks_forward}.go` | `backend/terminal/port_forward.go` |

ohssh adapts these components to its per-profile storage, SSH trust confirmation,
system credentials and terminal-host lifecycle.
