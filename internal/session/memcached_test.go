package session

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

func startTestMemcached(t *testing.T) (string, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen failed: %v", err)
	}

	var mu sync.Mutex
	data := make(map[string]string)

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
					line, err := r.ReadString('\n')
					if err != nil {
						return
					}
					parts := strings.Fields(strings.TrimRight(line, "\r\n"))
					if len(parts) == 0 {
						continue
					}
					switch parts[0] {
					case "set":
						size, _ := strconv.Atoi(parts[4])
						buf := make([]byte, size+2)
						if _, err := io.ReadFull(r, buf); err != nil {
							return
						}
						mu.Lock()
						data[parts[1]] = string(buf[:size])
						mu.Unlock()
						_, _ = io.WriteString(c, "STORED\r\n")
					case "get", "gets":
						mu.Lock()
						for _, k := range parts[1:] {
							if v, ok := data[k]; ok {
								if parts[0] == "gets" {
									_, _ = fmt.Fprintf(c, "VALUE %s 0 %d 1\r\n%s\r\n", k, len(v), v)
								} else {
									_, _ = fmt.Fprintf(c, "VALUE %s 0 %d\r\n%s\r\n", k, len(v), v)
								}
							}
						}
						mu.Unlock()
						_, _ = io.WriteString(c, "END\r\n")
					case "delete":
						mu.Lock()
						_, ok := data[parts[1]]
						delete(data, parts[1])
						mu.Unlock()
						if ok {
							_, _ = io.WriteString(c, "DELETED\r\n")
						} else {
							_, _ = io.WriteString(c, "NOT_FOUND\r\n")
						}
					default:
						_, _ = io.WriteString(c, "ERROR\r\n")
					}
				}
			}(conn)
		}
	}()

	return ln.Addr().String(), func() { _ = ln.Close() }
}

func TestMemcachedStore(t *testing.T) {
	addr, stop := startTestMemcached(t)
	defer stop()

	store := NewMemcachedStore(addr)
	sid, err := store.Create("usr-123", time.Hour)
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	if sid == "" {
		t.Fatal("expected non-empty session ID")
	}

	uid, err := store.GetUserID(sid)
	if err != nil {
		t.Fatalf("GetUserID failed: %v", err)
	}
	if uid != "usr-123" {
		t.Fatalf("expected usr-123, got %q", uid)
	}

	if err := store.Delete(sid); err != nil {
		t.Fatalf("Delete failed: %v", err)
	}

	uid, err = store.GetUserID(sid)
	if err != nil {
		t.Fatalf("GetUserID after delete failed: %v", err)
	}
	if uid != "" {
		t.Fatalf("expected empty userID after delete, got %q", uid)
	}
}
