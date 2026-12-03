package daemon

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
)

// Decode only the fields needed by attribution. Values such as file contents
// can be much larger than a scanner buffer, including inside an escaped patch.
type filesAIJSONFields map[string]filesAIJSONFields

var filesAIRecordFields = filesAIJSONFields{
	"type": nil, "cwd": nil, "sessionId": nil, "timestamp": nil, "isSidechain": nil,
	"message": {"content": {"*": {"type": nil, "name": nil, "input": {"file_path": nil}}}},
	"payload": {"type": nil, "name": nil, "cwd": nil, "id": nil, "turn_id": nil,
		"input": {"$patch": nil}, "arguments": {"$arguments": nil}},
}

type filesAIRecordLine struct {
	ctx      context.Context
	reader   *bufio.Reader
	size     int64
	complete bool
}

func (l *filesAIRecordLine) Read(p []byte) (int, error) {
	if l.complete {
		return 0, io.EOF
	}
	if err := l.ctx.Err(); err != nil {
		return 0, err
	}
	if _, err := l.reader.Peek(1); err != nil {
		return 0, err
	}
	data, _ := l.reader.Peek(min(len(p), l.reader.Buffered()))
	end := bytes.IndexByte(data, '\n')
	consumed := len(data)
	if end >= 0 {
		l.complete = true
		consumed = end + 1
		data = data[:end]
	}
	n := copy(p, data)
	_, _ = l.reader.Discard(consumed)
	l.size += int64(consumed)
	if l.complete {
		return n, io.EOF
	}
	return n, nil
}

func readFilesAIRecord(ctx context.Context, reader *bufio.Reader) ([]byte, int64, error) {
	line := &filesAIRecordLine{ctx: ctx, reader: reader}
	parser := filesAIJSON{input: bufio.NewReaderSize(line, 4096)}
	data, err := parser.parse(filesAIRecordFields)
	// Drain malformed records through the newline so their offsets remain usable.
	_, tailErr := io.Copy(io.Discard, parser.input)
	if tailErr != nil {
		return nil, 0, tailErr
	}
	if !line.complete {
		return nil, 0, io.EOF
	}
	if err != nil {
		return nil, line.size, nil
	}
	return data, line.size, nil
}

var errFilesAIJSON = errors.New("invalid transcript record")

type filesAIJSON struct {
	input *bufio.Reader
	out   bytes.Buffer
}

func (p *filesAIJSON) parse(fields filesAIJSONFields) ([]byte, error) {
	if err := p.value(fields, true, 0); err != nil {
		return nil, err
	}
	if _, err := p.nonSpace(); !errors.Is(err, io.EOF) {
		return nil, errFilesAIJSON
	}
	return p.out.Bytes(), nil
}

func (p *filesAIJSON) nonSpace() (byte, error) {
	for {
		b, err := p.input.ReadByte()
		if err != nil || b != ' ' && b != '\t' && b != '\r' && b != '\n' {
			return b, err
		}
	}
}

func (p *filesAIJSON) value(fields filesAIJSONFields, keep bool, depth int) error {
	if depth > 96 || p.out.Len() > 1<<20 {
		return errFilesAIJSON
	}
	b, err := p.nonSpace()
	if err != nil {
		return err
	}
	switch b {
	case '{', '[':
		return p.container(b, fields, keep, depth)
	case '"':
		stream := &filesAIJSONString{input: p.input}
		var data []byte
		_, patch := fields["$patch"]
		_, arguments := fields["$arguments"]
		switch {
		case keep && patch:
			data, err = json.Marshal(filesAIPatchPaths(stream))
		case keep && arguments:
			nested := filesAIJSON{input: bufio.NewReader(stream)}
			projected, parseErr := nested.parse(filesAIJSONFields{"patch": {"$patch": nil}, "input": {"$patch": nil}})
			var args struct{ Patch, Input []string }
			if parseErr == nil && json.Unmarshal(projected, &args) == nil {
				data, err = json.Marshal(append(args.Patch, args.Input...))
			} else {
				data = []byte("null")
			}
		case keep:
			value, readErr := io.ReadAll(io.LimitReader(stream, 8193))
			if readErr != nil {
				return readErr
			}
			if len(value) > 8192 {
				data = []byte("null")
			} else {
				data, err = json.Marshal(string(value))
			}
		}
		if err != nil {
			return err
		}
		if _, err := io.Copy(io.Discard, stream); err != nil {
			return err
		}
		if keep {
			p.out.Write(data)
		}
		return nil
	default:
		token := []byte{b}
		for len(token) < 128 {
			next, err := p.input.Peek(1)
			if err != nil || strings.ContainsRune(" \t\r\n,]}", rune(next[0])) {
				break
			}
			ch, _ := p.input.ReadByte()
			token = append(token, ch)
		}
		if !json.Valid(token) {
			return errFilesAIJSON
		}
		if keep {
			p.out.Write(token)
		}
		return nil
	}
}

func (p *filesAIJSON) container(open byte, fields filesAIJSONFields, keep bool, depth int) error {
	closeChar := byte('}')
	if open == '[' {
		closeChar = ']'
	}
	if keep {
		p.out.WriteByte(open)
	}
	first, emitted := true, false
	for {
		b, err := p.nonSpace()
		if err != nil {
			return err
		}
		if b == closeChar {
			if keep {
				p.out.WriteByte(closeChar)
			}
			return nil
		}
		if !first {
			if b != ',' {
				return errFilesAIJSON
			}
			b, err = p.nonSpace()
			if err != nil || b == closeChar {
				return errFilesAIJSON
			}
		}
		first = false
		key := "*"
		if open == '{' {
			if b != '"' {
				return errFilesAIJSON
			}
			stream := &filesAIJSONString{input: p.input}
			name, err := io.ReadAll(io.LimitReader(stream, 257))
			if err != nil {
				return err
			}
			if _, err := io.Copy(io.Discard, stream); err != nil {
				return err
			}
			key = string(name)
			if colon, err := p.nonSpace(); err != nil || colon != ':' {
				return errFilesAIJSON
			}
		} else {
			_ = p.input.UnreadByte()
		}
		child, wanted := fields[key]
		wanted = keep && wanted
		if wanted {
			if emitted {
				p.out.WriteByte(',')
			}
			if open == '{' {
				name, _ := json.Marshal(key)
				p.out.Write(name)
				p.out.WriteByte(':')
			}
			emitted = true
		}
		if err := p.value(child, wanted, depth+1); err != nil {
			return err
		}
	}
}

// filesAIJSONString presents unescaped string bytes without buffering the value.
type filesAIJSONString struct {
	input *bufio.Reader
	left  []byte
	done  bool
}

func (s *filesAIJSONString) Read(p []byte) (int, error) {
	n := 0
	for n < len(p) {
		if len(s.left) != 0 {
			copied := copy(p[n:], s.left)
			n += copied
			s.left = s.left[copied:]
			continue
		}
		if s.done {
			return n, io.EOF
		}
		b, err := s.input.ReadByte()
		if err != nil || b < 0x20 {
			return n, errFilesAIJSON
		}
		switch b {
		case '"':
			s.done = true
		case '\\':
			var raw [14]byte
			raw[0], raw[1] = '"', '\\'
			raw[2], err = s.input.ReadByte()
			if err != nil {
				return n, err
			}
			end := 3
			if raw[2] == 'u' {
				if _, err := io.ReadFull(s.input, raw[3:7]); err != nil {
					return n, err
				}
				end = 7
				if raw[3] == 'd' || raw[3] == 'D' {
					if pair, err := s.input.Peek(6); err == nil && pair[0] == '\\' && pair[1] == 'u' {
						copy(raw[7:], pair)
						_, _ = s.input.Discard(6)
						end = 13
					}
				}
			}
			raw[end] = '"'
			var decoded string
			if json.Unmarshal(raw[:end+1], &decoded) != nil {
				return n, errFilesAIJSON
			}
			s.left = []byte(decoded)
		default:
			p[n] = b
			n++
		}
	}
	return n, nil
}

func filesAIPatchPaths(stream io.Reader) []string {
	reader := bufio.NewReaderSize(stream, 8192)
	var paths []string
	started, ended := false, false
	for {
		data, err := reader.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			for errors.Is(err, bufio.ErrBufferFull) {
				_, err = reader.ReadSlice('\n')
			}
			if err == nil {
				continue
			}
			break
		}
		line := strings.TrimRight(string(data), "\r\n")
		switch {
		case !started:
			if line != "*** Begin Patch" {
				return nil
			}
			started = true
		case line == "*** End Patch":
			ended = true
		case !ended:
			for _, prefix := range []string{"*** Update File: ", "*** Add File: ", "*** Delete File: "} {
				if name, ok := strings.CutPrefix(line, prefix); ok && name != "" {
					paths = append(paths, name)
					break
				}
			}
		}
		if err != nil {
			break
		}
	}
	if !ended {
		return nil
	}
	return paths
}
