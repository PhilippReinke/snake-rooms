package main

import (
	"bufio"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const wsGUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"

type wsConn struct {
	conn net.Conn
	r    *bufio.Reader
	w    *bufio.Writer
	mu   sync.Mutex
}

func upgradeWS(w http.ResponseWriter, r *http.Request) (*wsConn, error) {
	origin, err := url.Parse(r.Header.Get("Origin"))
	if err != nil || origin.Host != r.Host ||
		(origin.Scheme != "http" && origin.Scheme != "https") {
		return nil, errors.New("invalid origin")
	}
	if r.Method != http.MethodGet ||
		!headerHas(r.Header, "Connection", "upgrade") ||
		!headerHas(r.Header, "Upgrade", "websocket") ||
		r.Header.Get("Sec-WebSocket-Version") != "13" {
		return nil, errors.New("invalid websocket request")
	}
	key := r.Header.Get("Sec-WebSocket-Key")
	decoded, err := base64.StdEncoding.DecodeString(key)
	if err != nil || len(decoded) != 16 {
		return nil, errors.New("invalid websocket key")
	}
	h, ok := w.(http.Hijacker)
	if !ok {
		return nil, errors.New("websocket unavailable")
	}
	conn, rw, err := h.Hijack()
	if err != nil {
		return nil, err
	}
	accept := sha1.Sum([]byte(key + wsGUID))
	_, err = rw.WriteString("HTTP/1.1 101 Switching Protocols\r\n" +
		"Upgrade: websocket\r\nConnection: Upgrade\r\n" +
		"Sec-WebSocket-Accept: " +
		base64.StdEncoding.EncodeToString(accept[:]) + "\r\n\r\n")
	if err == nil {
		err = rw.Flush()
	}
	if err != nil {
		conn.Close()
		return nil, err
	}
	return &wsConn{conn: conn, r: rw.Reader, w: rw.Writer}, nil
}

func headerHas(h http.Header, name, value string) bool {
	for _, part := range strings.Split(h.Get(name), ",") {
		if strings.EqualFold(strings.TrimSpace(part), value) {
			return true
		}
	}
	return false
}

// readText accepts one small, masked browser text frame at a time.
// Browsers do not fragment the short input messages used by this game.
func (c *wsConn) readText() ([]byte, error) {
	for {
		c.conn.SetReadDeadline(time.Now().Add(60 * time.Second))
		var head [2]byte
		if _, err := io.ReadFull(c.r, head[:]); err != nil {
			return nil, err
		}
		if head[0]&0x70 != 0 || head[0]&0x80 == 0 ||
			head[1]&0x80 == 0 {
			return nil, errors.New("invalid websocket frame")
		}
		opcode := head[0] & 15
		n := uint64(head[1] & 127)
		if n == 126 {
			var size [2]byte
			if _, err := io.ReadFull(c.r, size[:]); err != nil {
				return nil, err
			}
			n = uint64(binary.BigEndian.Uint16(size[:]))
		} else if n == 127 {
			var size [8]byte
			if _, err := io.ReadFull(c.r, size[:]); err != nil {
				return nil, err
			}
			n = binary.BigEndian.Uint64(size[:])
		}
		if n > 4096 || (opcode >= 8 && n > 125) {
			return nil, errors.New("websocket message too large")
		}
		var mask [4]byte
		if _, err := io.ReadFull(c.r, mask[:]); err != nil {
			return nil, err
		}
		data := make([]byte, int(n))
		if _, err := io.ReadFull(c.r, data); err != nil {
			return nil, err
		}
		for i := range data {
			data[i] ^= mask[i%4]
		}
		switch opcode {
		case 1:
			return data, nil
		case 8:
			return nil, io.EOF
		case 9:
			if err := c.writeFrame(10, data); err != nil {
				return nil, err
			}
		case 10:
			// A pong keeps the connection alive.
		default:
			return nil, errors.New("unsupported websocket frame")
		}
	}
}

func (c *wsConn) writeFrame(opcode byte, data []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	if err := c.bufferFrame(opcode, data); err != nil {
		return err
	}
	return c.w.Flush()
}

func (c *wsConn) writeRoomFrame(frame roomFrame, sent []*foodUpdate) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	for i, update := range frame.food {
		if update != nil && update != sent[i] {
			if err := c.bufferFrame(1, update.data); err != nil {
				return err
			}
			sent[i] = update
		}
	}
	if err := c.bufferFrame(1, frame.players); err != nil {
		return err
	}
	return c.w.Flush()
}

func (c *wsConn) bufferFrame(opcode byte, data []byte) error {
	header := []byte{0x80 | opcode}
	switch {
	case len(data) < 126:
		header = append(header, byte(len(data)))
	case len(data) <= 65535:
		header = append(header, 126, byte(len(data)>>8), byte(len(data)))
	default:
		header = append(header, 127, 0, 0, 0, 0,
			byte(len(data)>>24), byte(len(data)>>16),
			byte(len(data)>>8), byte(len(data)))
	}
	if _, err := c.w.Write(header); err != nil {
		return err
	}
	_, err := c.w.Write(data)
	return err
}

func (c *wsConn) close() { c.conn.Close() }
