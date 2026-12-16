package testvalkey

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type entry struct {
	value     string
	expiresAt time.Time
}

// Start launches an in-process RESP2-compatible Valkey server on localhost for tests.
func Start(t *testing.T) (string, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen failed: %v", err)
	}

	var mu sync.Mutex
	data := make(map[string]entry)

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				r := bufio.NewReader(c)
				for {
					args, err := readRESPCommand(r)
					if err != nil {
						return
					}
					if len(args) == 0 {
						continue
					}
					cmd := strings.ToUpper(args[0])
					switch cmd {
					case "HELLO":
						_, _ = io.WriteString(c, "-ERR unknown command 'HELLO'\r\n")
					case "CLIENT":
						_, _ = io.WriteString(c, "+OK\r\n")
					case "PING":
						_, _ = io.WriteString(c, "+PONG\r\n")
					case "SET":
						if len(args) < 3 {
							_, _ = io.WriteString(c, "-ERR wrong number of arguments for 'set'\r\n")
							continue
						}
						e := entry{value: args[2]}
						for i := 3; i < len(args)-1; i++ {
							if strings.EqualFold(args[i], "EX") {
								if secs, err := strconv.Atoi(args[i+1]); err == nil && secs > 0 {
									e.expiresAt = time.Now().Add(time.Duration(secs) * time.Second)
								}
							}
						}
						mu.Lock()
						data[args[1]] = e
						mu.Unlock()
						_, _ = io.WriteString(c, "+OK\r\n")
					case "GET":
						if len(args) < 2 {
							_, _ = io.WriteString(c, "-ERR wrong number of arguments for 'get'\r\n")
							continue
						}
						mu.Lock()
						e, ok := data[args[1]]
						if ok && !e.expiresAt.IsZero() && time.Now().After(e.expiresAt) {
							delete(data, args[1])
							ok = false
						}
						mu.Unlock()
						if !ok {
							_, _ = io.WriteString(c, "$-1\r\n")
						} else {
							_, _ = fmt.Fprintf(c, "$%d\r\n%s\r\n", len(e.value), e.value)
						}
					case "DEL":
						deleted := 0
						mu.Lock()
						for _, k := range args[1:] {
							if _, ok := data[k]; ok {
								delete(data, k)
								deleted++
							}
						}
						mu.Unlock()
						_, _ = fmt.Fprintf(c, ":%d\r\n", deleted)
					case "QUIT":
						_, _ = io.WriteString(c, "+OK\r\n")
						return
					default:
						_, _ = fmt.Fprintf(c, "-ERR unknown command '%s'\r\n", cmd)
					}
				}
			}(conn)
		}
	}()

	return "valkey://" + ln.Addr().String(), func() { _ = ln.Close() }
}

func readRESPCommand(r *bufio.Reader) ([]string, error) {
	line, err := r.ReadString('\n')
	if err != nil {
		return nil, err
	}
	line = strings.TrimRight(line, "\r\n")
	if line == "" {
		return nil, nil
	}
	if line[0] != '*' {
		return strings.Fields(line), nil
	}
	count, err := strconv.Atoi(line[1:])
	if err != nil {
		return nil, err
	}
	args := make([]string, 0, count)
	for i := 0; i < count; i++ {
		lenLine, err := r.ReadString('\n')
		if err != nil {
			return nil, err
		}
		lenLine = strings.TrimRight(lenLine, "\r\n")
		if len(lenLine) == 0 || lenLine[0] != '$' {
			return nil, fmt.Errorf("unexpected RESP bulk prefix: %q", lenLine)
		}
		n, err := strconv.Atoi(lenLine[1:])
		if err != nil {
			return nil, err
		}
		buf := make([]byte, n+2)
		if _, err := io.ReadFull(r, buf); err != nil {
			return nil, err
		}
		args = append(args, string(buf[:n]))
	}
	return args, nil
}
