package attachment

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"log/slog"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// File types of Table 4-25.
const (
	FilePicture byte = 0
	FileAudio   byte = 1
	FileVideo   byte = 2
	FileText    byte = 3
	FileOther   byte = 4
)

// Expectation is what the platform knows about an alarm whose attachments it
// asked the terminal to upload with 0x9208. The server accepts an upload only
// if its 32 byte alarm number matches one of these, so nobody who can reach
// the port can attach files to arbitrary alarms.
type Expectation struct {
	AlarmNumber string // 32 characters sent in 0x9208
	Phone       string // terminal phone number the instruction went to
	Ref         any    // opaque to this package, handed back to the Store
	Expires     time.Time
}

// Registry resolves alarm numbers to expectations.
type Registry interface {
	Lookup(alarmNumber string) (Expectation, bool)
}

// File is a completely received attachment.
type File struct {
	Name string
	Type byte
	Data []byte
}

// Store persists received files.
type Store interface {
	Save(ctx context.Context, exp Expectation, f File) error
}

// Config of the attachment server.
type Config struct {
	MaxFileBytes int           // refuse files larger than this (default 32 MiB)
	IdleTimeout  time.Duration // close silent connections (default 60 s)
	MaxConns     int           // simultaneous connections (default 64)
}

func (c *Config) defaults() {
	if c.MaxFileBytes <= 0 {
		c.MaxFileBytes = 32 << 20
	}
	if c.IdleTimeout <= 0 {
		c.IdleTimeout = 60 * time.Second
	}
	if c.MaxConns <= 0 {
		c.MaxConns = 64
	}
}

// Server accepts attachment connections.
type Server struct {
	cfg   Config
	reg   Registry
	store Store
	log   *slog.Logger

	mu     sync.Mutex
	ln     net.Listener
	conns  map[net.Conn]struct{}
	closed bool
	wg     sync.WaitGroup
}

// New creates a server. log may be nil.
func New(cfg Config, reg Registry, store Store, log *slog.Logger) *Server {
	cfg.defaults()
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return &Server{cfg: cfg, reg: reg, store: store, log: log, conns: map[net.Conn]struct{}{}}
}

// Serve accepts connections on ln until Close is called.
func (s *Server) Serve(ln net.Listener) error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return net.ErrClosed
	}
	s.ln = ln
	s.mu.Unlock()
	for {
		c, err := ln.Accept()
		if err != nil {
			s.mu.Lock()
			closed := s.closed
			s.mu.Unlock()
			if closed {
				return nil
			}
			return err
		}
		s.mu.Lock()
		if s.closed || len(s.conns) >= s.cfg.MaxConns {
			s.mu.Unlock()
			s.log.Warn("attachment: connection refused", "remote", c.RemoteAddr())
			_ = c.Close()
			continue
		}
		s.conns[c] = struct{}{}
		s.wg.Add(1)
		s.mu.Unlock()
		go func() {
			defer s.wg.Done()
			s.handle(c)
			s.mu.Lock()
			delete(s.conns, c)
			s.mu.Unlock()
		}()
	}
}

// Close stops accepting, drops open connections and waits for the handlers.
func (s *Server) Close() {
	s.mu.Lock()
	s.closed = true
	if s.ln != nil {
		_ = s.ln.Close()
	}
	for c := range s.conns {
		_ = c.Close()
	}
	s.mu.Unlock()
	s.wg.Wait()
}

type upload struct {
	typ  byte
	size uint32
	buf  []byte
	got  ranges
}

type connState struct {
	s      *Server
	c      net.Conn
	log    *slog.Logger
	serial atomic.Uint32
	exp    *Expectation
	phone  string
	files  map[string]*upload
}

func (s *Server) handle(c net.Conn) {
	defer c.Close()
	st := &connState{s: s, c: c, files: map[string]*upload{},
		log: s.log.With("remote", c.RemoteAddr().String())}
	r := bufio.NewReaderSize(c, 128<<10)
	for {
		_ = c.SetReadDeadline(time.Now().Add(s.cfg.IdleTimeout))
		p, err := ReadPacket(r)
		if err != nil {
			if !errors.Is(err, io.EOF) && !errors.Is(err, net.ErrClosed) {
				st.log.Info("attachment: connection ended", "err", err)
			}
			return
		}
		if p.Signal != nil {
			err = st.signal(p.Signal)
		} else {
			err = st.stream(p.Stream)
		}
		if err != nil {
			st.log.Warn("attachment: closing connection", "err", err)
			return
		}
	}
}

func (st *connState) send(msgID uint16, body []byte) error {
	frame, err := EncodeSignal(msgID, st.phone, uint16(st.serial.Add(1)), body)
	if err != nil {
		return err
	}
	_ = st.c.SetWriteDeadline(time.Now().Add(10 * time.Second))
	_, err = st.c.Write(frame)
	return err
}

// general answers with 0x8001; result: 0 ok, 1 failed, 2 bad message, 3 unsupported.
func (st *connState) general(m *Signal, result byte) error {
	b := make([]byte, 5)
	binary.BigEndian.PutUint16(b[0:2], m.Serial)
	binary.BigEndian.PutUint16(b[2:4], m.MsgID)
	b[4] = result
	return st.send(MsgGeneralResponse, b)
}

func trimField(b []byte) string {
	return strings.TrimRight(string(b), "\x00 ")
}

func (st *connState) signal(m *Signal) error {
	st.phone = m.Phone
	switch m.MsgID {
	case 0x0002: // heartbeat
		return st.general(m, 0)
	case MsgTerminalGeneral:
		return nil
	case MsgAttachmentInfo:
		return st.attachmentInfo(m)
	case MsgFileInfo:
		return st.fileInfo(m)
	case MsgFileComplete:
		return st.fileComplete(m)
	}
	return st.general(m, 3)
}

func (st *connState) attachmentInfo(m *Signal) error {
	if len(m.Body) < 57 {
		_ = st.general(m, 2)
		return errors.New("0x1210 too short")
	}
	num := trimField(m.Body[23:55])
	exp, ok := st.s.reg.Lookup(num)
	if !ok || (!exp.Expires.IsZero() && time.Now().After(exp.Expires)) {
		_ = st.general(m, 1)
		return errors.New("upload for an unknown or expired alarm number")
	}
	if exp.Phone != "" && strings.TrimLeft(exp.Phone, "0") != strings.TrimLeft(m.Phone, "0") {
		_ = st.general(m, 1)
		return errors.New("alarm number belongs to another terminal")
	}
	st.exp = &exp
	st.log = st.log.With("alarm", num, "phone", m.Phone)
	st.log.Info("attachment: upload started", "files", m.Body[56])
	return st.general(m, 0)
}

// parseNamed reads <len><name><type><size>, the layout of 0x1211 and 0x1212.
func parseNamed(b []byte) (name string, typ byte, size uint32, err error) {
	if len(b) < 1 || len(b) < 1+int(b[0])+5 {
		return "", 0, 0, errors.New("short file message")
	}
	k := int(b[0])
	name = string(b[1 : 1+k])
	typ = b[1+k]
	size = binary.BigEndian.Uint32(b[2+k : 6+k])
	return name, typ, size, nil
}

func (st *connState) fileInfo(m *Signal) error {
	if st.exp == nil {
		_ = st.general(m, 1)
		return errors.New("0x1211 before 0x1210")
	}
	name, typ, size, err := parseNamed(m.Body)
	if err != nil {
		_ = st.general(m, 2)
		return err
	}
	if int64(size) > int64(st.s.cfg.MaxFileBytes) {
		_ = st.general(m, 1)
		return errors.New("file larger than the configured limit")
	}
	if len(st.files) >= 32 {
		_ = st.general(m, 1)
		return errors.New("too many files on one connection")
	}
	st.files[name] = &upload{typ: typ, size: size, buf: make([]byte, size)}
	return st.general(m, 0)
}

func (st *connState) stream(p *Stream) error {
	u, ok := st.files[p.Name]
	if !ok {
		return errors.New("data for a file that was not announced")
	}
	end := uint64(p.Offset) + uint64(len(p.Data))
	if end > uint64(u.size) {
		return errors.New("data beyond the announced file size")
	}
	copy(u.buf[p.Offset:], p.Data)
	u.got.add(p.Offset, uint32(len(p.Data)))
	return nil
}

func (st *connState) fileComplete(m *Signal) error {
	name, typ, _, err := parseNamed(m.Body)
	if err != nil {
		_ = st.general(m, 2)
		return err
	}
	u, ok := st.files[name]
	if !ok {
		_ = st.general(m, 1)
		return errors.New("0x1212 for a file that was not announced")
	}
	gaps := u.got.gaps(u.size)
	if len(gaps) > 0 {
		st.log.Info("attachment: asking for retransmission", "file", name, "gaps", len(gaps))
		return st.send(MsgFileCompleteResp, completeResp(name, typ, 1, gaps))
	}
	if u.size > 0 {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		err = st.s.store.Save(ctx, *st.exp, File{Name: name, Type: u.typ, Data: u.buf})
		cancel()
		if err != nil {
			st.log.Error("attachment: saving failed", "file", name, "err", err)
			return st.send(MsgFileCompleteResp, completeResp(name, typ, 1, nil))
		}
	}
	st.log.Info("attachment: file stored", "file", name, "bytes", u.size)
	delete(st.files, name)
	return st.send(MsgFileCompleteResp, completeResp(name, typ, 0, nil))
}

func completeResp(name string, typ, result byte, gaps []span) []byte {
	if len(gaps) > 255 {
		gaps = gaps[:255]
	}
	var b bytes.Buffer
	b.WriteByte(byte(len(name)))
	b.WriteString(name)
	b.WriteByte(typ)
	b.WriteByte(result)
	b.WriteByte(byte(len(gaps)))
	for _, g := range gaps {
		var x [8]byte
		binary.BigEndian.PutUint32(x[0:4], g.off)
		binary.BigEndian.PutUint32(x[4:8], g.n)
		b.Write(x[:])
	}
	return b.Bytes()
}
