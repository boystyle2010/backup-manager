"""Archive encryption: AES-256-GCM in 1 MiB chunks ("CBMENC1"), streaming, authenticated.

File layout (all integers big-endian):
  header  = b"CBMENC1\\n" | log2N (1) | r (1) | p (1) | salt (16) | nonce prefix (7) | chunk size (4)   -> 38 bytes
  chunk i = AES-256-GCM(key, nonce = prefix | i (4) | last (1: 0 or 1), plaintext[i], aad = header)
key = scrypt(password, salt, N = 2^log2N, r, p, 32 bytes). The last chunk (possibly empty) has last = 1, so a
truncated, reordered or extended file fails to decrypt. Backups made before this format are openssl
"enc -aes-256-cbc -pbkdf2" files (they start with "Salted__"); they are still read through openssl.
Same format in Go: internal/crypt.
"""
import hashlib
import os
import struct

MAGIC = b"CBMENC1\n"
HEADER_LEN = len(MAGIC) + 3 + 16 + 7 + 4
CHUNK = 1024 * 1024
TAG = 16
LOG2N, R, P = 15, 8, 1


class DecryptError(ValueError):
    pass


def _key(password: str, salt: bytes, log2n: int, r: int, p: int) -> bytes:
    return hashlib.scrypt(password.encode(), salt=salt, n=2 ** log2n, r=r, p=p, maxmem=128 * 1024 * 1024, dklen=32)


def is_gcm_file(path) -> bool:
    try:
        with open(path, "rb") as f:
            return f.read(len(MAGIC)) == MAGIC
    except OSError:
        return False


def _nonce(prefix: bytes, i: int, last: bool) -> bytes:
    return prefix + struct.pack(">IB", i, 1 if last else 0)


def encrypt_file(src, dst, password: str, check_cancel=None):
    """Encrypts src into dst. check_cancel() is called per chunk (raise there to stop)."""
    from cryptography.hazmat.primitives.ciphers.aead import AESGCM
    if not password:
        raise ValueError("no password")
    salt, prefix = os.urandom(16), os.urandom(7)
    header = MAGIC + bytes([LOG2N, R, P]) + salt + prefix + struct.pack(">I", CHUNK)
    aes = AESGCM(_key(password, salt, LOG2N, R, P))
    fd = os.open(dst, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    with open(src, "rb") as fin, os.fdopen(fd, "wb") as fout:
        fout.write(header)
        i = 0
        cur = fin.read(CHUNK)
        while True:
            if check_cancel:
                check_cancel()
            nxt = fin.read(CHUNK) if len(cur) == CHUNK else b""
            last = not nxt
            fout.write(aes.encrypt(_nonce(prefix, i, last), cur, header))
            if last:
                break
            if i == 0xFFFFFFFF:
                raise ValueError("file too large")
            i, cur = i + 1, nxt


def _opens(aes, prefix, data, header, last) -> bool:
    """Chunk 0 opens with the other "last" flag: the password is right, the file was cut or extended."""
    try:
        aes.decrypt(_nonce(prefix, 0, last), data, header)
        return True
    except Exception:
        return False


def decrypt_file(src, dst, password: str, check_cancel=None):
    """Decrypts a CBMENC1 file. DecryptError on a wrong password or a damaged / modified file."""
    from cryptography.exceptions import InvalidTag
    from cryptography.hazmat.primitives.ciphers.aead import AESGCM
    fd = os.open(dst, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    with open(src, "rb") as fin, os.fdopen(fd, "wb") as fout:
        header = fin.read(HEADER_LEN)
        if len(header) != HEADER_LEN or not header.startswith(MAGIC):
            raise DecryptError("not a CBMENC1 file")
        log2n, r, p = header[8], header[9], header[10]
        salt, prefix = header[11:27], header[27:34]
        chunk = struct.unpack(">I", header[34:38])[0]
        if not (10 <= log2n <= 20 and 1 <= r <= 32 and 1 <= p <= 16 and 1024 <= chunk <= 16 * 1024 * 1024):
            raise DecryptError("unsupported parameters")
        aes = AESGCM(_key(password or "", salt, log2n, r, p))
        size = chunk + TAG
        i = 0
        cur = fin.read(size)
        while True:
            if check_cancel:
                check_cancel()
            nxt = fin.read(size) if len(cur) == size else b""
            last = not nxt
            if len(cur) < TAG:
                raise DecryptError("file truncated")
            try:
                fout.write(aes.decrypt(_nonce(prefix, i, last), cur, header))
            except InvalidTag:
                raise DecryptError("wrong password" if i == 0 and not _opens(aes, prefix, cur, header, not last)
                                   else "file damaged or modified")
            if last:
                return
            i, cur = i + 1, nxt
