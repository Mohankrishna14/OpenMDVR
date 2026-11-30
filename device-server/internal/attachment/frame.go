// Package attachment implements the "alarm attachment server" of
// T/JSATL 12-2017 section 4.6: the terminal opens a second TCP connection to
// the address given in message 0x9208 and uploads the photos / audio / video
// recorded around an ADAS or DSM alarm.
//
// Two kinds of packets share that connection:
//
//   - signalling packets: normal JT/T 808 frames (0x7E ... 0x7E, escaped,
//     XOR checksum) with the 2013 header;
//   - file stream packets: NOT framed with 0x7E; they start with the four
//     bytes 0x30 0x31 0x63 0x64, then a 50 byte file name, a 4 byte offset,
//     a 4 byte length and the data (Table 4-26).
//
// The package only needs the standard library.
package attachment

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// Message IDs used on the attachment connection.
const (
	MsgGeneralResponse  uint16 = 0x8001
	MsgTerminalGeneral  uint16 = 0x0001
	MsgAttachmentInfo   uint16 = 0x1210
	MsgFileInfo         uint16 = 0x1211
	MsgFileComplete     uint16 = 0x1212
	MsgFileCompleteResp uint16 = 0x9212
)

const (
	flag        = 0x7e
	streamMagic = "\x30\x31\x63\x64"
	// streamHeaderLen: magic(4) + name(50) + offset(4) + length(4).
	streamHeaderLen = 62
	// MaxStreamPayload bounds the data of one stream packet (spec: 64 KiB).
	MaxStreamPayload = 1 << 20
	maxSignalLen     = 64 << 10
)

// Signal is a decoded JT/T 808 frame.
type Signal struct {
	MsgID  uint16
	Phone  string // 12 BCD digits
	Serial uint16
	Body   []byte
}

// Stream is one file data packet.
type Stream struct {
	Name   string
	Offset uint32
	Data   []byte
}

// Packet is what ReadPacket returns: exactly one of Signal and Stream is set.
type Packet struct {
	Signal *Signal
	Stream *Stream
}

// ReadPacket reads the next signalling or stream packet.
func ReadPacket(r *bufio.Reader) (*Packet, error) {
	for {
		b, err := r.ReadByte()
		if err != nil {
			return nil, err
		}
		switch b {
		case flag:
			buf, err := readFrame(r)
			if err != nil {
				return nil, err
			}
			if len(buf) == 0 { // "7e 7e": the closing flag of the previous frame
				continue
			}
			s, err := decodeSignal(buf)
			if err != nil {
				return nil, err
			}
			return &Packet{Signal: s}, nil
		case streamMagic[0]:
			st, err := readStream(r)
			if err != nil {
				return nil, err
			}
			return &Packet{Stream: st}, nil
		default:
			return nil, fmt.Errorf("attachment: unexpected byte 0x%02x between packets", b)
		}
	}
}

func readFrame(r *bufio.Reader) ([]byte, error) {
	var raw []byte
	for {
		c, err := r.ReadByte()
		if err != nil {
			return nil, err
		}
		if c == flag {
			return unescape(raw)
		}
		if len(raw) >= maxSignalLen {
			return nil, errors.New("attachment: signalling frame too long")
		}
		raw = append(raw, c)
	}
}

func unescape(raw []byte) ([]byte, error) {
	out := make([]byte, 0, len(raw))
	for i := 0; i < len(raw); i++ {
		if raw[i] != 0x7d {
			out = append(out, raw[i])
			continue
		}
		i++
		if i >= len(raw) {
			return nil, errors.New("attachment: dangling escape byte")
		}
		switch raw[i] {
		case 0x01:
			out = append(out, 0x7d)
		case 0x02:
			out = append(out, 0x7e)
		default:
			return nil, fmt.Errorf("attachment: bad escape 0x7d 0x%02x", raw[i])
		}
	}
	return out, nil
}

func escape(b []byte) []byte {
	out := make([]byte, 0, len(b)+8)
	for _, c := range b {
		switch c {
		case 0x7d:
			out = append(out, 0x7d, 0x01)
		case 0x7e:
			out = append(out, 0x7d, 0x02)
		default:
			out = append(out, c)
		}
	}
	return out
}

func xor(b []byte) byte {
	var x byte
	for _, c := range b {
		x ^= c
	}
	return x
}

func decodeSignal(buf []byte) (*Signal, error) {
	// header(12) + checksum(1)
	if len(buf) < 13 {
		return nil, errors.New("attachment: signalling frame too short")
	}
	if xor(buf[:len(buf)-1]) != buf[len(buf)-1] {
		return nil, errors.New("attachment: bad checksum")
	}
	buf = buf[:len(buf)-1]
	props := binary.BigEndian.Uint16(buf[2:4])
	bodyLen := int(props & 0x03ff)
	hdr := 12
	if props&(1<<13) != 0 { // sub-packaged: total + index
		hdr += 4
	}
	if len(buf) < hdr+bodyLen {
		return nil, errors.New("attachment: body shorter than declared")
	}
	phone := make([]byte, 0, 12)
	for _, c := range buf[4:10] {
		phone = append(phone, '0'+c>>4, '0'+c&0x0f)
	}
	return &Signal{
		MsgID:  binary.BigEndian.Uint16(buf[0:2]),
		Phone:  string(phone),
		Serial: binary.BigEndian.Uint16(buf[10:12]),
		Body:   append([]byte(nil), buf[hdr:hdr+bodyLen]...),
	}, nil
}

func readStream(r *bufio.Reader) (*Stream, error) {
	hdr := make([]byte, streamHeaderLen-1) // first byte already consumed
	if _, err := io.ReadFull(r, hdr); err != nil {
		return nil, err
	}
	if !bytes.Equal(hdr[:3], []byte(streamMagic[1:])) {
		return nil, errors.New("attachment: bad stream frame header")
	}
	name := hdr[3:53]
	if i := bytes.IndexByte(name, 0); i >= 0 {
		name = name[:i]
	}
	off := binary.BigEndian.Uint32(hdr[53:57])
	n := binary.BigEndian.Uint32(hdr[57:61])
	if n > MaxStreamPayload {
		return nil, fmt.Errorf("attachment: stream payload of %d bytes is too large", n)
	}
	data := make([]byte, n)
	if _, err := io.ReadFull(r, data); err != nil {
		return nil, err
	}
	return &Stream{Name: string(name), Offset: off, Data: data}, nil
}

// EncodeSignal builds a complete 0x7E-framed JT/T 808-2013 message.
func EncodeSignal(msgID uint16, phone string, serial uint16, body []byte) ([]byte, error) {
	if len(body) > 0x3ff {
		return nil, errors.New("attachment: signalling body too long")
	}
	if len(phone) > 12 {
		return nil, errors.New("attachment: phone longer than 12 digits")
	}
	for len(phone) < 12 {
		phone = "0" + phone
	}
	h := make([]byte, 12, 12+len(body)+1)
	binary.BigEndian.PutUint16(h[0:2], msgID)
	binary.BigEndian.PutUint16(h[2:4], uint16(len(body)))
	for i := 0; i < 6; i++ {
		hi, lo := phone[2*i]-'0', phone[2*i+1]-'0'
		if hi > 9 || lo > 9 {
			return nil, errors.New("attachment: phone is not numeric")
		}
		h[4+i] = hi<<4 | lo
	}
	binary.BigEndian.PutUint16(h[10:12], serial)
	h = append(h, body...)
	h = append(h, xor(h))
	out := append([]byte{flag}, escape(h)...)
	return append(out, flag), nil
}

// EncodeStream builds one file data packet (used by tests and the simulator).
func EncodeStream(name string, offset uint32, data []byte) ([]byte, error) {
	if len(name) > 50 {
		return nil, errors.New("attachment: file name longer than 50 bytes")
	}
	b := make([]byte, 0, streamHeaderLen+len(data))
	b = append(b, streamMagic...)
	nm := make([]byte, 50)
	copy(nm, name)
	b = append(b, nm...)
	b = binary.BigEndian.AppendUint32(b, offset)
	b = binary.BigEndian.AppendUint32(b, uint32(len(data)))
	return append(b, data...), nil
}
