package gfrenew

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"strconv"
	"time"
)

// socks4Dialer implements SOCKS4 and SOCKS4a client dialing using stdlib only.
type socks4Dialer struct {
	proxyAddr string
	userID    string
	remoteDNS bool // true for socks4a
	timeout   time.Duration
}

func (d *socks4Dialer) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	if network != "tcp" && network != "tcp4" && network != "tcp6" {
		return nil, fmt.Errorf("socks4: unsupported network %q", network)
	}
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, fmt.Errorf("socks4: invalid target address %q: %w", addr, err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return nil, fmt.Errorf("socks4: invalid port %q", portStr)
	}

	var ipv4 net.IP
	useRemoteDNS := false
	if parsed := net.ParseIP(host); parsed != nil {
		ipv4 = parsed.To4()
		if ipv4 == nil {
			return nil, fmt.Errorf("socks4: IPv6 addresses are not supported: %s", host)
		}
	} else if d.remoteDNS {
		ipv4 = net.IPv4(0, 0, 0, 1).To4()
		useRemoteDNS = true
	} else {
		ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
		if err != nil {
			return nil, fmt.Errorf("socks4: resolve %s: %w", host, err)
		}
		for _, ip := range ips {
			if v4 := ip.IP.To4(); v4 != nil {
				ipv4 = v4
				break
			}
		}
		if ipv4 == nil {
			return nil, fmt.Errorf("socks4: no IPv4 address found for %s", host)
		}
	}

	dialer := &net.Dialer{Timeout: d.timeout}
	conn, err := dialer.DialContext(ctx, "tcp", d.proxyAddr)
	if err != nil {
		return nil, fmt.Errorf("socks4: connect proxy %s: %w", d.proxyAddr, err)
	}
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
		defer conn.SetDeadline(time.Time{})
	} else if d.timeout > 0 {
		_ = conn.SetDeadline(time.Now().Add(d.timeout))
		defer conn.SetDeadline(time.Time{})
	}

	// SOCKS4 request: VN(1) CD(1) DSTPORT(2) DSTIP(4) USERID\0 [DOMAIN\0]
	req := make([]byte, 0, 9+len(d.userID)+len(host)+1)
	req = append(req, 0x04, 0x01)
	var portBuf [2]byte
	binary.BigEndian.PutUint16(portBuf[:], uint16(port))
	req = append(req, portBuf[:]...)
	req = append(req, ipv4[0], ipv4[1], ipv4[2], ipv4[3])
	req = append(req, d.userID...)
	req = append(req, 0x00)
	if useRemoteDNS {
		req = append(req, host...)
		req = append(req, 0x00)
	}

	if _, err := conn.Write(req); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("socks4: write handshake: %w", err)
	}

	var resp [8]byte
	if _, err := io.ReadFull(conn, resp[:]); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("socks4: read handshake response: %w", err)
	}
	if resp[0] != 0x00 || resp[1] != 0x5A {
		_ = conn.Close()
		return nil, fmt.Errorf("socks4: proxy rejected connection (code 0x%02x)", resp[1])
	}
	return conn, nil
}
