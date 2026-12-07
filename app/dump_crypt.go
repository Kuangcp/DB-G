package app

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"io"
	"os"
)

// 整库加密容器：
//
//	magic[8] "DBGDUMP\0" | version[1] | flags[1] | iter[4] | salt[16] |
//	prefix[8] | kcv[3] | records
//
// record = len[4] | AES-GCM(plaintext chunk)。每块明文 1 MiB，
// nonce = prefix || uint32be(chunkIndex)，AAD = header || chunkIndex || last。
const (
	dumpMagicLen   = 8
	dumpVersion    = 1
	dumpChunkSize  = 1 << 20
	dumpSaltLen    = 16
	dumpPrefixLen  = 8
	dumpKCVLen     = 3
	dumpIterations = 600_000
	dumpKeyLen     = 32
)

var (
	dumpMagic = [dumpMagicLen]byte{'D', 'B', 'G', 'D', 'U', 'M', 'P', 0}

	// ErrEmptyPassphrase 表示开启加密但没有提供口令。
	ErrEmptyPassphrase = errors.New("dump: empty passphrase")
	// ErrWrongPassphrase 表示口令错误（KCV 不匹配）。
	ErrWrongPassphrase = errors.New("dump: wrong passphrase")
	// ErrCorruptDump 表示加密文件损坏、截断或被篡改。
	ErrCorruptDump = errors.New("dump: corrupt encrypted file")
)

type encryptWriter struct {
	w      io.Writer
	aead   cipher.AEAD
	header []byte
	prefix [dumpPrefixLen]byte
	buf    []byte
	index  uint32
	closed bool
}

// NewEncryptWriter 返回一个流式 AES-GCM 写入器；Close 会写最后一个块。
func NewEncryptWriter(w io.Writer, passphrase string) (io.WriteCloser, error) {
	if passphrase == "" {
		return nil, ErrEmptyPassphrase
	}
	key, salt, err := deriveDumpKey(passphrase)
	if err != nil {
		return nil, err
	}
	var prefix [dumpPrefixLen]byte
	if _, err := rand.Read(prefix[:]); err != nil {
		return nil, err
	}
	aead, err := newDumpAEAD(key)
	if err != nil {
		return nil, err
	}
	header := make([]byte, 0, dumpMagicLen+1+1+4+dumpSaltLen+dumpPrefixLen+dumpKCVLen)
	header = append(header, dumpMagic[:]...)
	header = append(header, dumpVersion, 0)
	var iter [4]byte
	binary.BigEndian.PutUint32(iter[:], dumpIterations)
	header = append(header, iter[:]...)
	header = append(header, salt...)
	header = append(header, prefix[:]...)
	header = append(header, dumpKCV(key)...)
	if _, err := w.Write(header); err != nil {
		return nil, err
	}
	return &encryptWriter{w: w, aead: aead, header: header, prefix: prefix}, nil
}

func (e *encryptWriter) Write(p []byte) (int, error) {
	if e.closed {
		return 0, errors.New("dump: write after close")
	}
	e.buf = append(e.buf, p...)
	for len(e.buf) >= dumpChunkSize {
		if err := e.writeRecord(e.buf[:dumpChunkSize], false); err != nil {
			return 0, err
		}
		e.buf = e.buf[dumpChunkSize:]
	}
	return len(p), nil
}

func (e *encryptWriter) Close() error {
	if e.closed {
		return nil
	}
	e.closed = true
	return e.writeRecord(e.buf, true)
}

func (e *encryptWriter) writeRecord(plain []byte, last bool) error {
	var nonce [12]byte
	copy(nonce[:dumpPrefixLen], e.prefix[:])
	binary.BigEndian.PutUint32(nonce[dumpPrefixLen:], e.index)
	aad := make([]byte, 0, len(e.header)+5)
	aad = append(aad, e.header...)
	var idx [4]byte
	binary.BigEndian.PutUint32(idx[:], e.index)
	aad = append(aad, idx[:]...)
	if last {
		aad = append(aad, 1)
	} else {
		aad = append(aad, 0)
	}
	sealed := e.aead.Seal(nil, nonce[:], plain, aad)
	var size [4]byte
	binary.BigEndian.PutUint32(size[:], uint32(len(sealed)))
	if _, err := e.w.Write(size[:]); err != nil {
		return err
	}
	if _, err := e.w.Write(sealed); err != nil {
		return err
	}
	e.index++
	return nil
}

type decryptReader struct {
	r      io.Reader
	aead   cipher.AEAD
	header []byte
	prefix [dumpPrefixLen]byte
	index  uint32
	buf    []byte
	eof    bool
}

// NewDecryptReader 校验头部和 KCV，并返回流式解密读取器。
func NewDecryptReader(r io.Reader, passphrase string) (io.Reader, error) {
	if passphrase == "" {
		return nil, ErrEmptyPassphrase
	}
	headLen := dumpMagicLen + 1 + 1 + 4 + dumpSaltLen + dumpPrefixLen + dumpKCVLen
	header := make([]byte, headLen)
	if _, err := io.ReadFull(r, header); err != nil {
		return nil, ErrCorruptDump
	}
	if string(header[:dumpMagicLen]) != string(dumpMagic[:]) {
		return nil, ErrCorruptDump
	}
	if header[dumpMagicLen] != dumpVersion || header[dumpMagicLen+1] != 0 {
		return nil, ErrCorruptDump
	}
	iter := binary.BigEndian.Uint32(header[dumpMagicLen+2:])
	if iter != dumpIterations {
		return nil, ErrCorruptDump
	}
	saltStart := dumpMagicLen + 1 + 1 + 4
	salt := header[saltStart : saltStart+dumpSaltLen]
	prefixStart := saltStart + dumpSaltLen
	var prefix [dumpPrefixLen]byte
	copy(prefix[:], header[prefixStart:prefixStart+dumpPrefixLen])
	kcv := header[prefixStart+dumpPrefixLen:]
	key, err := deriveDumpKeyWithSalt(passphrase, salt, iter)
	if err != nil {
		return nil, err
	}
	if subtle.ConstantTimeCompare(kcv, dumpKCV(key)) != 1 {
		return nil, ErrWrongPassphrase
	}
	aead, err := newDumpAEAD(key)
	if err != nil {
		return nil, err
	}
	return &decryptReader{r: r, aead: aead, header: header, prefix: prefix}, nil
}

func (d *decryptReader) Read(p []byte) (int, error) {
	if len(d.buf) > 0 {
		n := copy(p, d.buf)
		d.buf = d.buf[n:]
		return n, nil
	}
	if d.eof {
		return 0, io.EOF
	}
	plain, last, err := d.readRecord()
	if err != nil {
		return 0, err
	}
	if last {
		d.eof = true
		if len(plain) == 0 {
			return 0, io.EOF
		}
	} else if len(plain) == 0 {
		return 0, ErrCorruptDump
	}
	d.buf = plain
	n := copy(p, d.buf)
	d.buf = d.buf[n:]
	return n, nil
}

func (d *decryptReader) readRecord() ([]byte, bool, error) {
	var size [4]byte
	if _, err := io.ReadFull(d.r, size[:]); err != nil {
		return nil, false, ErrCorruptDump
	}
	n := binary.BigEndian.Uint32(size[:])
	if n > dumpChunkSize+uint32(d.aead.Overhead()) {
		return nil, false, ErrCorruptDump
	}
	sealed := make([]byte, n)
	if _, err := io.ReadFull(d.r, sealed); err != nil {
		return nil, false, ErrCorruptDump
	}
	var nonce [12]byte
	copy(nonce[:dumpPrefixLen], d.prefix[:])
	binary.BigEndian.PutUint32(nonce[dumpPrefixLen:], d.index)
	for _, last := range []bool{false, true} {
		aad := make([]byte, 0, len(d.header)+5)
		aad = append(aad, d.header...)
		var idx [4]byte
		binary.BigEndian.PutUint32(idx[:], d.index)
		aad = append(aad, idx[:]...)
		if last {
			aad = append(aad, 1)
		} else {
			aad = append(aad, 0)
		}
		plain, err := d.aead.Open(nil, nonce[:], sealed, aad)
		if err == nil {
			d.index++
			return plain, last, nil
		}
	}
	return nil, false, ErrCorruptDump
}

func deriveDumpKey(passphrase string) ([]byte, []byte, error) {
	salt := make([]byte, dumpSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return nil, nil, err
	}
	key, err := deriveDumpKeyWithSalt(passphrase, salt, dumpIterations)
	return key, salt, err
}

func deriveDumpKeyWithSalt(passphrase string, salt []byte, iter uint32) ([]byte, error) {
	return pbkdf2.Key(sha256.New, passphrase, salt, int(iter), dumpKeyLen)
}

func newDumpAEAD(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// dumpKCV 是 AES-ECB(key, 0^16) 的前 3 字节，只用于快速识别错口令。
func dumpKCV(key []byte) []byte {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil
	}
	var zero [aes.BlockSize]byte
	var out [aes.BlockSize]byte
	block.Encrypt(out[:], zero[:])
	return append([]byte(nil), out[:dumpKCVLen]...)
}

// IsEncryptedDump 报告文件是否以整库加密头开始；用于导入弹窗自动识别。
func IsEncryptedDump(path string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	var head [dumpMagicLen]byte
	n, err := io.ReadFull(f, head[:])
	if err != nil && err != io.ErrUnexpectedEOF && err != io.EOF {
		return false, err
	}
	return n == len(head) && string(head[:]) == string(dumpMagic[:]), nil
}
