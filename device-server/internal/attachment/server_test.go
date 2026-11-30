package attachment

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"net"
	"sync"
	"testing"
	"time"
)

const testAlarm = "0123456789abcdef0123456789abcdef"

type memStore struct {
	mu    sync.Mutex
	files map[string][]byte
	refs  []any
}

func (m *memStore) Save(_ context.Context, e Expectation, f File) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.files == nil {
		m.files = map[string][]byte{}
	}
	m.files[f.Name] = append([]byte(nil), f.Data...)
	m.refs = append(m.refs, e.Ref)
	return nil
}

func (m *memStore) get(n string) ([]byte, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.files[n]
	return b, ok
}

func start(t *testing.T) (addr string, st *memStore, reg *MemoryRegistry) {
	t.Helper()
	reg = NewMemoryRegistry()
	reg.Add(Expectation{AlarmNumber: testAlarm, Phone: "377077392614", Ref: "alarm-1",
		Expires: time.Now().Add(time.Minute)})
	st = &memStore{}
	srv := New(Config{MaxFileBytes: 1 << 20, IdleTimeout: 5 * time.Second}, reg, st, nil)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go srv.Serve(ln)
	t.Cleanup(srv.Close)
	return ln.Addr().String(), st, reg
}

type client struct {
	t *testing.T
	c net.Conn
	r *bufio.Reader
	n uint16
}

func dial(t *testing.T, addr string) *client {
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return &client{t: t, c: c, r: bufio.NewReader(c)}
}

func (c *client) sig(id uint16, body []byte) {
	c.n++
	f, err := EncodeSignal(id, "377077392614", c.n, body)
	if err != nil {
		c.t.Fatal(err)
	}
	c.c.Write(f)
}

func (c *client) stream(name string, off uint32, d []byte) {
	f, _ := EncodeStream(name, off, d)
	c.c.Write(f)
}

func (c *client) read() *Signal {
	c.c.SetReadDeadline(time.Now().Add(3 * time.Second))
	p, err := ReadPacket(c.r)
	if err != nil {
		c.t.Fatal(err)
	}
	if p.Signal == nil {
		c.t.Fatal("expected signal")
	}
	return p.Signal
}

func info1210(alarm string) []byte {
	b := make([]byte, 57)
	copy(b[0:7], "MC20201")
	copy(b[23:55], alarm)
	b[56] = 1
	return b
}

func named(name string, typ byte, size uint32) []byte {
	b := []byte{byte(len(name))}
	b = append(b, name...)
	b = append(b, typ)
	return binary.BigEndian.AppendUint32(b, size)
}

func expectOK(t *testing.T, s *Signal, forMsg uint16) {
	t.Helper()
	if s.MsgID != MsgGeneralResponse || len(s.Body) != 5 ||
		binary.BigEndian.Uint16(s.Body[2:4]) != forMsg || s.Body[4] != 0 {
		t.Fatalf("expected OK reply to 0x%04x, got %+v", forMsg, s)
	}
}

func TestFullUploadWithRetransmission(t *testing.T) {
	addr, store, _ := start(t)
	c := dial(t, addr)

	name := "00_64_6402_0_" + testAlarm + ".jpg"
	data := make([]byte, 150_000)
	for i := range data {
		data[i] = byte(i * 7)
	}

	c.sig(MsgAttachmentInfo, info1210(testAlarm))
	expectOK(t, c.read(), MsgAttachmentInfo)
	c.sig(MsgFileInfo, named(name, FilePicture, uint32(len(data))))
	expectOK(t, c.read(), MsgFileInfo)

	// first and third chunk only: the middle one is lost
	c.stream(name, 0, data[:65536])
	c.stream(name, 131072, data[131072:])
	c.sig(MsgFileComplete, named(name, FilePicture, uint32(len(data))))
	r := c.read()
	if r.MsgID != MsgFileCompleteResp {
		t.Fatalf("got 0x%04x", r.MsgID)
	}
	k := int(r.Body[0])
	if r.Body[1+k+1] != 1 || r.Body[1+k+2] != 1 {
		t.Fatalf("want retransmit request, body %x", r.Body)
	}
	off := binary.BigEndian.Uint32(r.Body[1+k+3:])
	n := binary.BigEndian.Uint32(r.Body[1+k+7:])
	if off != 65536 || n != 131072-65536 {
		t.Fatalf("gap %d+%d", off, n)
	}
	if _, ok := store.get(name); ok {
		t.Fatal("stored an incomplete file")
	}

	c.stream(name, off, data[off:off+n])
	c.sig(MsgFileComplete, named(name, FilePicture, uint32(len(data))))
	r = c.read()
	if r.MsgID != MsgFileCompleteResp || r.Body[1+k+1] != 0 || r.Body[1+k+2] != 0 {
		t.Fatalf("want success, body %x", r.Body)
	}
	got, ok := store.get(name)
	if !ok || !bytes.Equal(got, data) {
		t.Fatal("file not stored intact")
	}
	if store.refs[0] != "alarm-1" {
		t.Fatalf("ref %v", store.refs[0])
	}
}

func TestUnknownAlarmIsRefusedAndClosed(t *testing.T) {
	addr, _, _ := start(t)
	c := dial(t, addr)
	c.sig(MsgAttachmentInfo, info1210("ffffffffffffffffffffffffffffffff"))
	r := c.read()
	if r.Body[4] != 1 {
		t.Fatalf("result %d", r.Body[4])
	}
	c.c.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := ReadPacket(c.r); err == nil {
		t.Fatal("connection should be closed")
	}
}

func TestWrongTerminalIsRefused(t *testing.T) {
	addr, _, _ := start(t)
	c := dial(t, addr)
	f, _ := EncodeSignal(MsgAttachmentInfo, "000000000001", 1, info1210(testAlarm))
	c.c.Write(f)
	if r := c.read(); r.Body[4] != 1 {
		t.Fatalf("result %d", r.Body[4])
	}
}

func TestFileInfoBeforeAttachmentInfoAndOversize(t *testing.T) {
	addr, _, _ := start(t)
	c := dial(t, addr)
	c.sig(MsgFileInfo, named("a.jpg", 0, 10))
	if r := c.read(); r.Body[4] != 1 {
		t.Fatal("0x1211 without 0x1210 must fail")
	}
	c = dial(t, addr)
	c.sig(MsgAttachmentInfo, info1210(testAlarm))
	expectOK(t, c.read(), MsgAttachmentInfo)
	c.sig(MsgFileInfo, named("big.h264", FileVideo, 5<<20))
	if r := c.read(); r.Body[4] != 1 {
		t.Fatal("oversize must fail")
	}
}

func TestStreamBeyondAnnouncedSizeClosesConnection(t *testing.T) {
	addr, _, _ := start(t)
	c := dial(t, addr)
	c.sig(MsgAttachmentInfo, info1210(testAlarm))
	expectOK(t, c.read(), MsgAttachmentInfo)
	c.sig(MsgFileInfo, named("a.jpg", 0, 10))
	expectOK(t, c.read(), MsgFileInfo)
	c.stream("a.jpg", 5, make([]byte, 20))
	c.c.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := ReadPacket(c.r); err == nil {
		t.Fatal("connection should be closed")
	}
}

func TestExpiredExpectation(t *testing.T) {
	addr, _, reg := start(t)
	reg.Add(Expectation{AlarmNumber: testAlarm, Expires: time.Now().Add(-time.Second)})
	c := dial(t, addr)
	c.sig(MsgAttachmentInfo, info1210(testAlarm))
	if r := c.read(); r.Body[4] != 1 {
		t.Fatal("expired alarm accepted")
	}
}

func TestFrameRoundTripWithEscapes(t *testing.T) {
	body := []byte{0x7e, 0x7d, 0x01, 0x7e, 0x00}
	f, err := EncodeSignal(0x1234, "13800138000", 9, body)
	if err != nil {
		t.Fatal(err)
	}
	p, err := ReadPacket(bufio.NewReader(bytes.NewReader(f)))
	if err != nil {
		t.Fatal(err)
	}
	s := p.Signal
	if s.MsgID != 0x1234 || s.Serial != 9 || s.Phone != "013800138000" || !bytes.Equal(s.Body, body) {
		t.Fatalf("%+v", s)
	}
	f[3] ^= 0xff // corrupt
	if _, err := ReadPacket(bufio.NewReader(bytes.NewReader(f))); err == nil {
		t.Fatal("corruption not detected")
	}
}

func TestRanges(t *testing.T) {
	var r ranges
	r.add(10, 10)
	r.add(0, 5)
	r.add(5, 5)  // adjacent: merges all into 0..20
	r.add(15, 2) // contained
	if g := r.gaps(30); len(g) != 1 || g[0] != (span{20, 10}) {
		t.Fatalf("%v", g)
	}
	if g := r.gaps(20); len(g) != 0 {
		t.Fatalf("%v", g)
	}
	var e ranges
	if g := e.gaps(7); len(g) != 1 || g[0] != (span{0, 7}) {
		t.Fatalf("%v", g)
	}
}
