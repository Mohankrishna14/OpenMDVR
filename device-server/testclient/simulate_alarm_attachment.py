"""
Simulates an ADAS/DSM camera (T/JSATL 12-2017) raising a driver alarm WITH a
photo, to test the whole "alert image in the dashboard" path without waiting
for the real camera:

    0x0200 (with DSM additional info 0x65)  ->  server records the alarm
    server -> 0x9208 (where to upload)      ->  this script connects there
    0x1210 / 0x1211 / file stream / 0x1212  ->  server stores the photo
    server -> 0x9212 (upload complete)

The picture then appears under the alarm in the dashboard (Notifications and
the device panel). Like simulate.py it shares no code with the Go server.

    python simulate_alarm_attachment.py --terminal 377077392614 \
        --host 127.0.0.1 --port 8808 --attach-host 127.0.0.1

--attach-host overrides the address the server announces in 0x9208 (useful
when the announced PUBLIC_IP is not reachable from the machine running this
script). The terminal must exist in `devices` and be active.
"""
import argparse
import base64
import socket
import struct
import time
from datetime import datetime, timedelta, timezone

from simulate import bcd_encode, build_frame, parse_reply, recv_frame

STREAM_MAGIC = bytes([0x30, 0x31, 0x63, 0x64])

# A small valid JPEG (320x180) used when --image is not given.
DEFAULT_JPEG = base64.b64decode(
"""
/9j/4AAQSkZJRgABAQAAAQABAAD/2wBDAA0JCgsKCA0LCgsODg0PEyAVExISEyccHhcgLikxMC4pLSwzOko+MzZGNywtQFdBRkxO
UlNSMj5aYVpQYEpRUk//2wBDAQ4ODhMREyYVFSZPNS01T09PT09PT09PT09PT09PT09PT09PT09PT09PT09PT09PT09PT09PT09P
T09PT09PT0//wAARCAC0AUADASIAAhEBAxEB/8QAHwAAAQUBAQEBAQEAAAAAAAAAAAECAwQFBgcICQoL/8QAtRAAAgEDAwIEAwUF
BAQAAAF9AQIDAAQRBRIhMUEGE1FhByJxFDKBkaEII0KxwRVS0fAkM2JyggkKFhcYGRolJicoKSo0NTY3ODk6Q0RFRkdISUpTVFVW
V1hZWmNkZWZnaGlqc3R1dnd4eXqDhIWGh4iJipKTlJWWl5iZmqKjpKWmp6ipqrKztLW2t7i5usLDxMXGx8jJytLT1NXW19jZ2uHi
4+Tl5ufo6erx8vP09fb3+Pn6/8QAHwEAAwEBAQEBAQEBAQAAAAAAAAECAwQFBgcICQoL/8QAtREAAgECBAQDBAcFBAQAAQJ3AAEC
AxEEBSExBhJBUQdhcRMiMoEIFEKRobHBCSMzUvAVYnLRChYkNOEl8RcYGRomJygpKjU2Nzg5OkNERUZHSElKU1RVVldYWVpjZGVm
Z2hpanN0dXZ3eHl6goOEhYaHiImKkpOUlZaXmJmaoqOkpaanqKmqsrO0tba3uLm6wsPExcbHyMnK0tPU1dbX2Nna4uPk5ebn6Onq
8vP09fb3+Pn6/9oADAMBAAIRAxEAPwDlKKKK9M5BaKKKRSClpKWpKQUUUVIxaKKKTKQtFFFSygpaSlqWUFFFFJjQtFFFSUFLSUtS
UFFFFIaFoooqShaKKKkoKKKKRSFoooqRhS0lLSZSClpKWpZSCiiipGLRRRSKQUtJS1JSKNFFFe+fPC0UUUikFLSUtSUgoooqRi0U
UUmUhaKKKllBVyPTLyQR7IgTIVCrvXPzcLkZyAcjk8ciqdb9lfWcctpLc3CSeU8JVhEwkjCsu4MQMMoAOOp+706VLKMr7BdbLV/K
+W7JEJyPnIO0/Tn1px067WdIDF+8edrdRuHMgIBHX/aHPTmtCLULVdMt42k/e20BMY2niQvJx+To2f8AZ9alOoWb6l9p+0BUg1KW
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
"""
)


def bcd_time_gmt8(dt: datetime) -> bytes:
    t = dt.astimezone(timezone(timedelta(hours=8)))
    return bytes(int(f"{v:02d}", 16) for v in (t.year % 100, t.month, t.day, t.hour, t.minute, t.second))


def alarm_item(terminal7: bytes, now: datetime, alarm_id: int, kind: int, attachments: int):
    """Additional info 0x65 (DSM): 31 bytes of alarm data + 16 byte alarm sign."""
    when = bcd_time_gmt8(now)
    sign = terminal7.ljust(7, b"\x00") + when + bytes([1, attachments, 0])  # serial, attachments, reserved
    assert len(sign) == 16
    data = (
        struct.pack(">IBBB", alarm_id, 1, kind, 2)  # id, flag=start, type, level 2
        + bytes([0])  # fatigue level
        + bytes(4)  # reserved
        + bytes([35])  # speed km/h
        + struct.pack(">H", 20)  # altitude
        + struct.pack(">II", 22_543_210, 114_054_321)  # lat, lon
        + when
        + struct.pack(">H", 0)  # vehicle status
        + sign
    )
    assert len(data) == 47
    return sign, bytes([0x65, len(data)]) + data


def location_body(now: datetime, extra: bytes) -> bytes:
    return (
        struct.pack(">II", 0, 0b11)  # alarm flags: none; status: ACC on + positioned
        + struct.pack(">II", 22_543_210, 114_054_321)
        + struct.pack(">HHH", 20, 350, 90)  # altitude, speed (0.1 km/h), direction
        + bcd_time_gmt8(now)
        + extra
    )


def read_until(sock, wanted, timeout=15.0):
    """Reads frames until one with an ID in `wanted` arrives; returns it."""
    end = time.time() + timeout
    while time.time() < end:
        msg_id, serial, phone, body = parse_reply(recv_frame(sock, timeout=max(0.5, end - time.time())))
        if msg_id in wanted:
            return msg_id, serial, body
        print(f"   (ignoring 0x{msg_id:04x})")
    raise TimeoutError(f"no message in {sorted(hex(w) for w in wanted)} within {timeout}s")


def parse_9208(body: bytes):
    k = body[0]
    host = body[1 : 1 + k].decode()
    tcp, udp = struct.unpack(">HH", body[1 + k : 5 + k])
    sign = body[5 + k : 21 + k]
    number = body[21 + k : 53 + k]
    return host, tcp, sign, number


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--host", default="127.0.0.1")
    ap.add_argument("--port", type=int, default=8808)
    ap.add_argument("--terminal", required=True, help="jt808_terminal_id, up to 12 digits")
    ap.add_argument("--attach-host", help="connect here instead of the address announced in 0x9208")
    ap.add_argument("--image", help="JPEG file to upload instead of the built-in test picture")
    ap.add_argument("--chunk", type=int, default=2000, help="bytes per file stream packet")
    ap.add_argument("--lose-chunk", action="store_true", help="skip one chunk to exercise retransmission")
    ap.add_argument("--kind", type=lambda x: int(x, 0), default=0x02, help="DSM alarm type (0x02 phone call)")
    args = ap.parse_args()

    jpeg = open(args.image, "rb").read() if args.image else DEFAULT_JPEG
    phone = bcd_encode(args.terminal, 6)
    serial = 0

    def send(sock, msg_id, body):
        nonlocal serial
        serial += 1
        sock.sendall(build_frame(msg_id, phone, serial, body))

    sock = socket.create_connection((args.host, args.port), timeout=5.0)
    reg = (
        struct.pack(">HH", 0, 0) + b"SIMUL".ljust(5, b"\x00") + b"MC202-SIM".ljust(20, b"\x00")
        + b"MC20201" + bytes([1]) + "SIM".encode("gbk")
    )
    send(sock, 0x0100, reg)
    msg_id, _, body = read_until(sock, {0x8100})
    if body[2] != 0:
        raise SystemExit(f"registration rejected (result {body[2]}): is the terminal provisioned and active?")
    send(sock, 0x0102, body[3:])
    read_until(sock, {0x8001})
    print("registered and authenticated")

    now = datetime.now(timezone.utc)
    sign, item = alarm_item(b"MC20201", now, alarm_id=int(time.time()) & 0xFFFF, kind=args.kind, attachments=1)
    send(sock, 0x0200, location_body(now, item))
    print("sent 0x0200 with a DSM alarm; waiting for the upload instruction (0x9208)...")
    _, _, body = read_until(sock, {0x9208})
    host, tcp, echoed_sign, number = parse_9208(body)
    assert echoed_sign == sign, "server did not echo the alarm identification number"
    print(f"0x9208: upload to {host}:{tcp}, alarm number {number.decode()}")
    host = args.attach_host or host

    up = socket.create_connection((host, tcp), timeout=5.0)
    serial2 = 0

    def send2(msg_id, body):
        nonlocal serial2
        serial2 += 1
        up.sendall(build_frame(msg_id, phone, serial2, body))

    def expect_ok(for_id):
        _, _, b = read_until(up, {0x8001})
        assert struct.unpack(">H", b[2:4])[0] == for_id, "reply is for another message"
        assert b[4] == 0, f"server refused 0x{for_id:04x} (result {b[4]})"

    name = f"00_65_6502_0_{number.decode()}.jpg".encode()
    info = bytes([len(name)]) + name + struct.pack(">I", len(jpeg))
    send2(0x1210, b"MC20201" + sign + number + bytes([0, 1]) + info)
    expect_ok(0x1210)
    send2(0x1211, bytes([len(name)]) + name + bytes([0]) + struct.pack(">I", len(jpeg)))
    expect_ok(0x1211)

    chunks = [(o, jpeg[o : o + args.chunk]) for o in range(0, len(jpeg), args.chunk)]
    lost = None
    if args.lose_chunk and len(chunks) > 2:
        lost = chunks.pop(1)
        print(f"deliberately skipping the chunk at offset {lost[0]}")
    for off, data in chunks:
        up.sendall(STREAM_MAGIC + name.ljust(50, b"\x00") + struct.pack(">II", off, len(data)) + data)
    done = bytes([len(name)]) + name + bytes([0]) + struct.pack(">I", len(jpeg))
    send2(0x1212, done)
    while True:
        _, _, b = read_until(up, {0x9212})
        k = b[0]
        result, count = b[1 + k + 1], b[1 + k + 2]
        if result == 0:
            print("0x9212: upload complete, the photo is stored")
            break
        gaps = [struct.unpack(">II", b[1 + k + 3 + 8 * i : 1 + k + 11 + 8 * i]) for i in range(count)]
        print(f"0x9212: server asks for {gaps}; retransmitting")
        for off, ln in gaps:
            up.sendall(STREAM_MAGIC + name.ljust(50, b"\x00") + struct.pack(">II", off, ln) + jpeg[off : off + ln])
        send2(0x1212, done)
    up.close()
    sock.close()
    print("done: open the dashboard (Notifications, or the device panel) to see the picture")


if __name__ == "__main__":
    main()
