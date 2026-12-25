package main

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

func isDigitsOnly(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// normalizeListenAddr accepts a bare port ("8099", "18099"), ":18099", or
// "host:18099" and returns a valid Go net.Listen address plus its numeric port.
// When raw is a bare port, defaultHost ("" for all interfaces, "127.0.0.1" for
// loopback) determines the host prefix.
func normalizeListenAddr(raw, defaultHost string) (string, int, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", 0, fmt.Errorf("listen address cannot be empty")
	}
	if isDigitsOnly(trimmed) {
		p, err := strconv.Atoi(trimmed)
		if err != nil || p < 1 || p > 65535 {
			return "", 0, fmt.Errorf("port %q out of range (expected 1-65535)", trimmed)
		}
		if defaultHost == "" {
			return fmt.Sprintf(":%d", p), p, nil
		}
		return net.JoinHostPort(defaultHost, strconv.Itoa(p)), p, nil
	}

	host, portStr, err := net.SplitHostPort(trimmed)
	if err != nil {
		return "", 0, fmt.Errorf("invalid listen address %q (expected port like 8099 or host:port like 127.0.0.1:8099)", trimmed)
	}
	p, err := strconv.Atoi(portStr)
	if err != nil || p < 1 || p > 65535 {
		return "", 0, fmt.Errorf("port %q out of range (expected 1-65535)", portStr)
	}
	if host == "" {
		return fmt.Sprintf(":%d", p), p, nil
	}
	return net.JoinHostPort(host, strconv.Itoa(p)), p, nil
}

func extractPortOrDefault(addr string, fallback int) int {
	if _, p, err := normalizeListenAddr(addr, ""); err == nil && p > 0 {
		return p
	}
	return fallback
}

func replaceOriginPort(originURL string, port int) string {
	if originURL == "" || port <= 0 {
		return originURL
	}
	u, err := url.Parse(originURL)
	if err != nil || u.Host == "" {
		return originURL
	}
	host := u.Hostname()
	if host == "" {
		return originURL
	}
	u.Host = net.JoinHostPort(host, strconv.Itoa(port))
	return strings.TrimRight(u.String(), "/")
}

// isOwnRunboxDaemon checks whether the process listening on addr is already an
// active runboxd instance (for example when re-running `sudo runbox setup`).
func isOwnRunboxDaemon(addr string) bool {
	base := normalizeLocalURL(addr, "")
	if base == "" {
		return false
	}
	c := &http.Client{Timeout: 400 * time.Millisecond}
	resp, err := c.Get(base + "/health")
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false
	}
	if resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		return false
	}
	var payload struct {
		Status  string `json:"status"`
		Version string `json:"version"`
	}
	if json.NewDecoder(resp.Body).Decode(&payload) != nil {
		return false
	}
	return (payload.Status == "healthy" || payload.Status == "ok") && payload.Version != ""
}

// isListenAddrFree probes whether addr can be bound by TCP, checking both the
// target interface and IPv4 loopback when addr binds all interfaces.
func isListenAddrFree(addr string, allowOwnRunbox bool) bool {
	norm, port, err := normalizeListenAddr(addr, "")
	if err != nil {
		return false
	}
	ln, err := net.Listen("tcp", norm)
	if err != nil {
		return allowOwnRunbox && isOwnRunboxDaemon(norm)
	}
	_ = ln.Close()

	host, _, _ := net.SplitHostPort(norm)
	if host == "" || host == "0.0.0.0" || host == "::" {
		loopAddr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
		ln2, err2 := net.Listen("tcp", loopAddr)
		if err2 != nil {
			return allowOwnRunbox && isOwnRunboxDaemon(loopAddr)
		}
		_ = ln2.Close()
	}
	return true
}

// suggestFreeListenAddr returns preferred (normalized) if free, or scans upward
// for the next available TCP port on the same host interface.
func suggestFreeListenAddr(preferred, defaultHost string, excludePort int, allowOwnRunbox bool) (addr string, port int, origPort int, shifted bool) {
	norm, orig, err := normalizeListenAddr(preferred, defaultHost)
	if err != nil {
		if defaultHost == "" {
			norm, orig = ":8099", 8099
		} else {
			norm, orig = net.JoinHostPort(defaultHost, "8100"), 8100
		}
	}
	if orig != excludePort && isListenAddrFree(norm, allowOwnRunbox) {
		return norm, orig, orig, false
	}
	host, _, _ := net.SplitHostPort(norm)
	for offset := 1; offset <= 200; offset++ {
		candPort := orig + offset
		if candPort > 65535 {
			candPort = 18000 + offset
		}
		if candPort == excludePort {
			continue
		}
		// Keep default admin port 8100 free when auto-shifting business port 8099.
		if defaultHost == "" && orig == 8099 && candPort == 8100 {
			continue
		}
		var candAddr string
		if host == "" {
			candAddr = fmt.Sprintf(":%d", candPort)
		} else {
			candAddr = net.JoinHostPort(host, strconv.Itoa(candPort))
		}
		if isListenAddrFree(candAddr, false) {
			return candAddr, candPort, orig, true
		}
	}
	return norm, orig, orig, false
}

func askAvailableListenAddr(p *prompter, label, preferred, defaultHost string, excludePort int, checkOccupancy bool) (string, int) {
	defAddr, _, origPort, shifted := suggestFreeListenAddr(preferred, defaultHost, excludePort, true)
	if !checkOccupancy {
		if norm, pt, err := normalizeListenAddr(preferred, defaultHost); err == nil && pt != excludePort {
			defAddr = norm
			shifted = false
		}
	}
	if shifted {
		if origPort == excludePort {
			p.println(p.tr(
				fmt.Sprintf("  提示: 端口 %d 已分配给业务监听，已自动切换推荐端口 %s", origPort, defAddr),
				fmt.Sprintf("  Note: port %d is already assigned to the business listener; suggesting %s", origPort, defAddr),
			))
		} else {
			p.println(p.tr(
				fmt.Sprintf("  提示: 检测到端口 %d 已被本机其他进程占用，已自动推荐空闲地址 %s", origPort, defAddr),
				fmt.Sprintf("  Note: port %d is already in use on this host; suggesting free address %s", origPort, defAddr),
			))
		}
	}
	for {
		raw := p.askLine(label, defAddr)
		norm, port, err := normalizeListenAddr(raw, defaultHost)
		if err != nil {
			p.println(p.tr(
				"  请输入有效端口号（1-65535，如 8099 或 18099）或 主机:端口（如 127.0.0.1:8099）。",
				"  Please enter a valid port (1-65535, e.g. 8099 or 18099) or host:port (e.g. 127.0.0.1:8099).",
			))
			continue
		}
		if excludePort > 0 && port == excludePort {
			p.println(p.tr(
				fmt.Sprintf("  管理后台端口不能与业务端口 (%d) 相同，请换一个端口。", excludePort),
				fmt.Sprintf("  Admin port cannot be the same as the business port (%d).", excludePort),
			))
			continue
		}
		if checkOccupancy && !isListenAddrFree(norm, true) {
			if !p.askYesNo(p.tr(
				fmt.Sprintf("  检测到 %s 当前已被其他进程占用，仍要使用该地址吗?", norm),
				fmt.Sprintf("  %s is currently in use by another process. Use it anyway?", norm),
			), false) {
				if nextAddr, _, _, ok := suggestFreeListenAddr(norm, defaultHost, excludePort, false); ok {
					defAddr = nextAddr
				}
				continue
			}
		}
		return norm, port
	}
}
