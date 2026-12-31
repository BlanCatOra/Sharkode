"""Produce byte-exact patches from compressed ZIP entries, including APK signing blocks."""
import hashlib
from pathlib import Path
import struct
import sys
import zipfile


def entries(path, data):
    with zipfile.ZipFile(path) as apk:
        for entry in apk.infolist():
            if entry.compress_size < 128:
                continue
            pos = entry.header_offset
            start = pos + 30 + sum(struct.unpack_from('<HH', data, pos + 26))
            yield start, data[start:start+entry.compress_size]


def patch(source, target, build):
    old, new = source.read_bytes(), target.read_bytes()
    offsets = {chunk: start for start, chunk in entries(source, old)}
    out = bytearray(b'SKD1' + hashlib.sha256(old).digest() + hashlib.sha256(new).digest())
    out.extend(struct.pack('>I', len(new)))
    pos = 0
    for start, chunk in sorted(entries(target, new)):
        if chunk not in offsets:
            continue
        if start > pos:
            out.extend(struct.pack('>i', start-pos))
            out.extend(new[pos:start])
        out.extend(struct.pack('>iI', -len(chunk), offsets[chunk]))
        pos = start + len(chunk)
    if pos < len(new):
        out.extend(struct.pack('>i', len(new)-pos))
        out.extend(new[pos:])
    path = Path(f'{target}.from-{build}.delta')
    if len(out) >= len(new):
        path.unlink(missing_ok=True)
        return
    path.write_bytes(out)
    print(f'{path.name}: {len(out):,} / {len(new):,} bytes ({len(out)/len(new):.1%})')


if __name__ == '__main__':
    patch(Path(sys.argv[1]), Path(sys.argv[2]), int(sys.argv[3]))
