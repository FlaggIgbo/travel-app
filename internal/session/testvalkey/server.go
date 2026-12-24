package testvalkey

import (
	"bufio"
	"errors"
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

type memoryStore struct {
	mu   sync.Mutex
	data map[string]entry
}

func (s *memoryStore) getLiveLocked(key string, now time.Time) (entry, bool) {
	e, ok := s.data[key]
	if !ok {
		return entry{}, false
	}
	if !e.expiresAt.IsZero() && !now.Before(e.expiresAt) {
		delete(s.data, key)
		return entry{}, false
	}
	return e, true
}

func (s *memoryStore) set(key string, e entry) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data[key] = e
}

func (s *memoryStore) get(key string) (entry, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.getLiveLocked(key, time.Now())
}

func (s *memoryStore) del(keys []string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	deleted := 0
	for _, k := range keys {
		if _, ok := s.getLiveLocked(k, now); ok {
			delete(s.data, k)
			deleted++
		}
	}
	return deleted
}

func (s *memoryStore) incr(key string) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	e, ok := s.getLiveLocked(key, now)
	var val int64
	if ok {
		parsed, err := strconv.ParseInt(e.value, 10, 64)
		if err != nil {
			return 0, errors.New("value is not an integer or out of range")
		}
		val = parsed
	}
	val++
	e.value = strconv.FormatInt(val, 10)
	if !ok {
		e.expiresAt = time.Time{}
	}
	s.data[key] = e
	return val, nil
}

func (s *memoryStore) pexpire(key string, ms int64) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	e, ok := s.getLiveLocked(key, now)
	if !ok {
		return 0
	}
	if ms <= 0 {
		delete(s.data, key)
		return 1
	}
	e.expiresAt = now.Add(time.Duration(ms) * time.Millisecond)
	s.data[key] = e
	return 1
}

func (s *memoryStore) pttl(key string) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	e, ok := s.getLiveLocked(key, now)
	if !ok {
		return -2
	}
	if e.expiresAt.IsZero() {
		return -1
	}
	remaining := e.expiresAt.Sub(now).Milliseconds()
	if remaining <= 0 {
		delete(s.data, key)
		return -2
	}
	return remaining
}

// evalFixedWindow executes the fixed-window INCR/PEXPIRE/PTTL Lua script atomically.
func (s *memoryStore) evalFixedWindow(key string, windowMS int64) (int64, int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	e, ok := s.getLiveLocked(key, now)
	var count int64
	if !ok {
		count = 1
		e = entry{value: "1"}
	} else {
		val, err := strconv.ParseInt(e.value, 10, 64)
		if err != nil {
			return 0, 0, errors.New("value is not an integer or out of range")
		}
		count = val + 1
		e.value = strconv.FormatInt(count, 10)
	}
	if count == 1 {
		e.expiresAt = now.Add(time.Duration(windowMS) * time.Millisecond)
	}
	s.data[key] = e
	var pttl int64 = -1
	if !e.expiresAt.IsZero() {
		pttl = e.expiresAt.Sub(now).Milliseconds()
	}
	return count, pttl, nil
}

// Start launches an in-process RESP2-compatible Valkey server on localhost for tests.
func Start(t *testing.T) (string, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen failed: %v", err)
	}

	store := &memoryStore{data: make(map[string]entry)}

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
						now := time.Now()
						for i := 3; i < len(args); i++ {
							switch strings.ToUpper(args[i]) {
							case "EX":
								if i+1 < len(args) {
									if secs, err := strconv.Atoi(args[i+1]); err == nil && secs > 0 {
										e.expiresAt = now.Add(time.Duration(secs) * time.Second)
									}
									i++
								}
							case "PX":
								if i+1 < len(args) {
									if ms, err := strconv.Atoi(args[i+1]); err == nil && ms > 0 {
										e.expiresAt = now.Add(time.Duration(ms) * time.Millisecond)
									}
									i++
								}
							}
						}
						store.set(args[1], e)
						_, _ = io.WriteString(c, "+OK\r\n")
					case "GET":
						if len(args) < 2 {
							_, _ = io.WriteString(c, "-ERR wrong number of arguments for 'get'\r\n")
							continue
						}
						e, ok := store.get(args[1])
						if !ok {
							_, _ = io.WriteString(c, "$-1\r\n")
						} else {
							_, _ = fmt.Fprintf(c, "$%d\r\n%s\r\n", len(e.value), e.value)
						}
					case "DEL":
						deleted := store.del(args[1:])
						_, _ = fmt.Fprintf(c, ":%d\r\n", deleted)
					case "INCR":
						if len(args) < 2 {
							_, _ = io.WriteString(c, "-ERR wrong number of arguments for 'incr'\r\n")
							continue
						}
						val, err := store.incr(args[1])
						if err != nil {
							_, _ = fmt.Fprintf(c, "-ERR %s\r\n", err.Error())
							continue
						}
						_, _ = fmt.Fprintf(c, ":%d\r\n", val)
					case "PEXPIRE":
						if len(args) < 3 {
							_, _ = io.WriteString(c, "-ERR wrong number of arguments for 'pexpire'\r\n")
							continue
						}
						ms, err := strconv.ParseInt(args[2], 10, 64)
						if err != nil {
							_, _ = io.WriteString(c, "-ERR value is not an integer or out of range\r\n")
							continue
						}
						_, _ = fmt.Fprintf(c, ":%d\r\n", store.pexpire(args[1], ms))
					case "PTTL":
						if len(args) < 2 {
							_, _ = io.WriteString(c, "-ERR wrong number of arguments for 'pttl'\r\n")
							continue
						}
						_, _ = fmt.Fprintf(c, ":%d\r\n", store.pttl(args[1]))
					case "EVAL":
						if len(args) < 5 {
							_, _ = io.WriteString(c, "-ERR wrong number of arguments for 'eval'\r\n")
							continue
						}
						script := strings.ToLower(args[1])
						if !strings.Contains(script, "incr") ||
							!strings.Contains(script, "pexpire") ||
							!strings.Contains(script, "pttl") {
							_, _ = io.WriteString(c, "-ERR unsupported lua script\r\n")
							continue
						}
						numkeys, err := strconv.Atoi(args[2])
						if err != nil || numkeys != 1 || len(args) < 5 {
							_, _ = io.WriteString(c, "-ERR unsupported lua script arguments\r\n")
							continue
						}
						windowMS, err := strconv.ParseInt(args[4], 10, 64)
						if err != nil || windowMS <= 0 {
							_, _ = io.WriteString(c, "-ERR invalid window milliseconds\r\n")
							continue
						}
						count, pttl, err := store.evalFixedWindow(args[3], windowMS)
						if err != nil {
							_, _ = fmt.Fprintf(c, "-ERR %s\r\n", err.Error())
							continue
						}
						_, _ = fmt.Fprintf(c, "*2\r\n:%d\r\n:%d\r\n", count, pttl)
					case "EVALSHA":
						_, _ = io.WriteString(c, "-NOSCRIPT No matching script. Please use EVAL.\r\n")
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
