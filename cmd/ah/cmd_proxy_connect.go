package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

func cmdProxyConnect(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(stdout, "usage: ah proxy-connect <host> <port>")
		fmt.Fprintln(stdout, "Open a TCP tunnel using HTTPS_PROXY, or connect directly when NO_PROXY matches.")
		return 0
	}
	if len(args) != 2 {
		fmt.Fprintln(stderr, "usage: ah proxy-connect <host> <port>")
		return 2
	}
	port, err := strconv.Atoi(args[1])
	if err != nil || port < 1 || port > 65535 {
		fmt.Fprintln(stderr, "proxy-connect: port must be between 1 and 65535")
		return 2
	}
	host := strings.Trim(args[0], "[]")
	target := net.JoinHostPort(host, strconv.Itoa(port))
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var conn net.Conn
	var reader io.Reader
	if noProxyMatch(host, os.Getenv("NO_PROXY"), os.Getenv("no_proxy")) {
		conn, err = (&net.Dialer{}).DialContext(ctx, "tcp", target)
	} else {
		proxy := os.Getenv("HTTPS_PROXY")
		if proxy == "" {
			proxy = os.Getenv("https_proxy")
		}
		if proxy == "" {
			fmt.Fprintln(stderr, "proxy-connect: HTTPS_PROXY is not set")
			return 1
		}
		conn, reader, err = connectThroughProxy(ctx, proxy, target, stderr)
	}
	if err != nil {
		if _, refused := err.(errProxyRefused); !refused {
			fmt.Fprintln(stderr, err)
		}
		return 1
	}
	defer conn.Close()
	return tunnel(stdin, stdout, conn, reader)
}

func connectThroughProxy(ctx context.Context, proxyURL, target string, stderr io.Writer) (net.Conn, io.Reader, error) {
	parsed, err := url.Parse(proxyURL)
	if err != nil || parsed.Scheme != "http" || parsed.Host == "" || parsed.User != nil {
		return nil, nil, fmt.Errorf("proxy-connect: HTTPS_PROXY must be an http://host:port URL without credentials")
	}
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", parsed.Host)
	if err != nil {
		return nil, nil, fmt.Errorf("proxy-connect: %w", err)
	}
	if err := conn.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		conn.Close()
		return nil, nil, err
	}
	if _, err := fmt.Fprintf(conn, "CONNECT %s HTTP/1.1\r\nHost: %s\r\nProxy-Connection: Keep-Alive\r\n\r\n", target, target); err != nil {
		conn.Close()
		return nil, nil, err
	}
	br := bufio.NewReader(conn)
	status, err := br.ReadString('\n')
	if err != nil {
		conn.Close()
		return nil, nil, fmt.Errorf("proxy-connect: reading proxy response: %w", err)
	}
	ok := strings.Contains(status, " 200 ") || strings.HasSuffix(strings.TrimSpace(status), " 200")
	for {
		line, readErr := br.ReadString('\n')
		if readErr != nil {
			conn.Close()
			return nil, nil, fmt.Errorf("proxy-connect: reading proxy headers: %w", readErr)
		}
		if line == "\r\n" || line == "\n" {
			break
		}
	}
	if !ok {
		answer := strings.TrimSpace(status)
		if line, _ := br.ReadString('\n'); strings.TrimSpace(line) != "" {
			answer = strings.TrimSpace(line)
		}
		fmt.Fprintln(stderr, answer)
		conn.Close()
		return nil, nil, errProxyRefused{}
	}
	_ = conn.SetDeadline(time.Time{})
	return conn, br, nil
}

type errProxyRefused struct{}

func (errProxyRefused) Error() string { return "proxy refused the CONNECT request" }

func noProxyMatch(host, upper, lower string) bool {
	if upper == "" {
		upper = lower
	}
	candidate := strings.TrimSuffix(strings.ToLower(strings.Trim(host, "[]")), ".")
	ip := net.ParseIP(candidate)
	for _, item := range strings.Split(upper, ",") {
		entry := strings.TrimSpace(strings.ToLower(item))
		if entry == "" {
			continue
		}
		if entryIP := net.ParseIP(strings.Trim(entry, "[]")); entryIP != nil {
			if ip != nil && ip.Equal(entryIP) {
				return true
			}
			continue
		}
		entry = strings.TrimSuffix(entry, ".")
		if strings.HasPrefix(entry, ".") {
			domain := strings.TrimPrefix(entry, ".")
			if candidate == domain || strings.HasSuffix(candidate, "."+domain) {
				return true
			}
		} else if candidate == entry {
			return true
		}
	}
	return false
}

func tunnel(stdin io.Reader, stdout io.Writer, conn net.Conn, remote io.Reader) int {
	type result struct {
		side string
		err  error
	}
	finished := make(chan result, 2)
	go func() {
		_, err := io.Copy(conn, stdin)
		if cw, ok := conn.(interface{ CloseWrite() error }); ok {
			_ = cw.CloseWrite()
		}
		finished <- result{side: "stdin", err: err}
	}()
	go func() {
		_, err := io.Copy(stdout, remote)
		if cw, ok := conn.(interface{ CloseRead() error }); ok {
			_ = cw.CloseRead()
		}
		finished <- result{side: "remote", err: err}
	}()
	first := <-finished
	if first.err != nil && first.err != io.EOF {
		_ = conn.Close()
		return 1
	}
	if first.side == "remote" {
		_ = conn.Close()
		return 0
	}
	second := <-finished
	_ = conn.Close()
	if second.err != nil && second.err != io.EOF {
		return 1
	}
	return 0
}
