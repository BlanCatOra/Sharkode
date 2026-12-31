"""Local-only fixture for the same WebSocket frames accepted by Cloud/liveSpeech."""
import base64
import hashlib
import json
import struct


def speech(handler):
    assert 'Authorization' not in handler.headers and 'Cookie' not in handler.headers
    key = handler.headers['Sec-WebSocket-Key']+'258EAFA5-E914-47DA-95CA-C5AB0DC85B11'
    handler.protocol_version = 'HTTP/1.1'
    handler.send_response(101)
    handler.send_header('Upgrade', 'websocket')
    handler.send_header('Connection', 'Upgrade')
    handler.send_header('Sec-WebSocket-Accept', base64.b64encode(hashlib.sha1(key.encode()).digest()).decode())
    handler.end_headers()
    handler.close_connection = True

    def send(text, done, sentence_end=False):
        payload = json.dumps(dict(text=text, done=done, sentenceEnd=sentence_end)).encode()
        handler.wfile.write(bytes([129, len(payload)])+payload)
        handler.wfile.flush()

    pcm = bytearray()
    while True:
        op, size = handler.rfile.read(2)
        assert size & 128
        size &= 127
        if size == 126:
            size = struct.unpack('>H', handler.rfile.read(2))[0]
        assert 0 < size <= 3200
        mask = handler.rfile.read(4)
        payload = bytes(b ^ mask[i % 4] for i, b in enumerate(handler.rfile.read(size)))
        if op == 129 and payload == b'finish':
            # A later phrase can include up to 320 ms of silent pre-roll.
            samples = [v for v, in struct.iter_unpack('<h', pcm)]
            loud = [i for i, v in enumerate(samples) if abs(v) > 400]
            assert loud and loud[0] <= 5120
            assert 4600 <= loud[-1] - loud[0] <= 5000
            assert 7160 <= len(samples) - loud[-1] <= 7700
            assert not any(pcm[-6400:])
            send('点击星标。打开字幕。', True)
            return
        assert op == 130 and size % 2 == 0
        if not pcm:
            send('点击', False)
            send('点击星标。', False, True)
            send('点击星标。打开', False)
            send('点击星标。打开字幕。', False, True)
        pcm.extend(payload)
