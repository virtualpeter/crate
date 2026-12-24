package aea

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"encoding/pem"
	"fmt"
	"math/big"
	"os"
	"time"
)

// WriteOptions controls a generated profile-0 archive.
type WriteOptions struct {
	SegmentSize        uint32
	SegmentsPerCluster uint32
	Compression        byte
}

// WriteSigned writes raw Apple Archive bytes as a signed profile-0 AEA.
// Tests use it to build tiny archives without Apple tools.
func WriteSigned(dest string, raw []byte, key *ecdsa.PrivateKey, certDER []byte, opt WriteOptions) error {
	if opt.SegmentSize == 0 {
		opt.SegmentSize = 1 << 20
	}
	if opt.SegmentsPerCluster == 0 {
		opt.SegmentsPerCluster = 256
	}
	if opt.Compression == 0 {
		opt.Compression = '-'
	}
	if opt.Compression != '-' {
		return fmt.Errorf("aea: WriteSigned only stores uncompressed segments")
	}
	if key == nil {
		var err error
		key, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return err
		}
	}
	if len(certDER) == 0 {
		var err error
		certDER, err = selfSigned(key)
		if err != nil {
			return err
		}
	}
	pub, err := key.PublicKey.Bytes()
	if err != nil {
		return err
	}
	auth := encodeAuth(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certDER}))
	var enc, salt [32]byte
	if _, err := rand.Read(enc[:]); err != nil {
		return err
	}
	if _, err := rand.Read(salt[:]); err != nil {
		return err
	}
	amk, err := profile0MainKey(enc[:], salt[:], pub)
	if err != nil {
		return err
	}

	type packed struct {
		plain, stored []byte
		sum           [32]byte
	}
	var segs []packed
	for off := 0; off < len(raw) || len(raw) == 0 && len(segs) == 0; {
		end := off + int(opt.SegmentSize)
		if end > len(raw) {
			end = len(raw)
		}
		plain := raw[off:end]
		segs = append(segs, packed{plain: plain, stored: plain, sum: sha256.Sum256(plain)})
		off = end
		if len(raw) == 0 {
			break
		}
	}

	nClusters := (len(segs) + int(opt.SegmentsPerCluster) - 1) / int(opt.SegmentsPerCluster)
	if nClusters == 0 {
		nClusters = 1
	}
	clusterHMAC := make([][]byte, nClusters)
	clusterBody := make([][]byte, nClusters)
	pak, err := paddingKey(amk)
	if err != nil {
		return err
	}
	padHMAC := hmac.New(sha256.New, pak).Sum(nil)

	for c := nClusters - 1; c >= 0; c-- {
		start := c * int(opt.SegmentsPerCluster)
		end := start + int(opt.SegmentsPerCluster)
		if end > len(segs) {
			end = len(segs)
		}
		info := make([]byte, int(opt.SegmentsPerCluster)*40)
		hmacs := make([]byte, int(opt.SegmentsPerCluster)*32)
		var data []byte
		ck, err := clusterKey(amk, uint32(c))
		if err != nil {
			return err
		}
		for i := 0; i < int(opt.SegmentsPerCluster); i++ {
			if start+i >= end {
				break
			}
			seg := segs[start+i]
			binary.LittleEndian.PutUint32(info[i*40:], uint32(len(seg.plain)))
			binary.LittleEndian.PutUint32(info[i*40+4:], uint32(len(seg.stored)))
			copy(info[i*40+8:], seg.sum[:])
			sk, err := segmentKey(ck, uint32(i))
			if err != nil {
				return err
			}
			copy(hmacs[i*32:], hmacAD(sk, seg.stored, nil))
			data = append(data, seg.stored...)
		}
		var next []byte
		if c == nClusters-1 {
			next = padHMAC
		} else {
			next = clusterHMAC[c+1]
		}
		chek, err := clusterHeaderKey(ck)
		if err != nil {
			return err
		}
		ad := append(append([]byte(nil), next...), hmacs...)
		clusterHMAC[c] = hmacAD(chek, info, ad)
		body := append([]byte(nil), info...)
		body = append(body, next...)
		body = append(body, hmacs...)
		body = append(body, data...)
		clusterBody[c] = body
	}

	root := make([]byte, rootHdrSize)
	// container size filled after we know the file length
	binary.LittleEndian.PutUint64(root[0:], uint64(len(raw)))
	binary.LittleEndian.PutUint32(root[16:], opt.SegmentSize)
	binary.LittleEndian.PutUint32(root[20:], opt.SegmentsPerCluster)
	root[24] = opt.Compression
	root[25] = 2

	prologueNoSig := 12 + len(auth) + prologueTail
	fileSize := prologueNoSig
	for _, body := range clusterBody {
		fileSize += len(body)
	}
	binary.LittleEndian.PutUint64(root[8:], uint64(fileSize))

	rhek, err := rootHeaderKey(amk)
	if err != nil {
		return err
	}
	rootAD := append(append([]byte(nil), clusterHMAC[0]...), auth...)
	rootHMAC := hmacAD(rhek, root, rootAD)

	out := make([]byte, 0, fileSize)
	hdr := make([]byte, 12)
	copy(hdr[:4], magicAEA)
	binary.LittleEndian.PutUint32(hdr[8:], uint32(len(auth)))
	out = append(out, hdr...)
	out = append(out, auth...)
	sigOff := len(out)
	out = append(out, make([]byte, sigSize)...)
	out = append(out, enc[:]...)
	out = append(out, salt[:]...)
	out = append(out, rootHMAC...)
	out = append(out, root...)
	out = append(out, clusterHMAC[0]...)
	for _, body := range clusterBody {
		out = append(out, body...)
	}
	if len(out) != fileSize {
		return fmt.Errorf("aea: wrote %d bytes, want %d", len(out), fileSize)
	}

	hashed := append([]byte(nil), out[:sigOff+sigSize+encSize+saltSize+hmacSize+rootHdrSize+hmacSize]...)
	sum := sha256.Sum256(hashed)
	sig, err := ecdsa.SignASN1(rand.Reader, key, sum[:])
	if err != nil {
		return err
	}
	if len(sig) > sigSize {
		return fmt.Errorf("aea: signature is %d bytes", len(sig))
	}
	copy(out[sigOff:], sig)
	return os.WriteFile(dest, out, 0644)
}

func encodeAuth(certPEM []byte) []byte {
	key := []byte("com.apple.ias.signature.certificate-chain")
	n := 4 + len(key) + 1 + len(certPEM)
	out := make([]byte, n)
	binary.LittleEndian.PutUint32(out, uint32(n))
	copy(out[4:], key)
	copy(out[4+len(key)+1:], certPEM)
	return out
}

func selfSigned(key *ecdsa.PrivateKey) ([]byte, error) {
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "crate-aea-test"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
	}
	return x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
}

// AppendDir appends a directory entry to an Apple Archive stream.
func AppendDir(dst []byte, path string, mode uint32) []byte {
	return appendAA(dst, 'D', path, "", mode, 0, nil, nil, 0)
}

// AppendFile appends a regular file entry to an Apple Archive stream.
func AppendFile(dst []byte, path string, mode uint32, data []byte, xattrs map[string][]byte) []byte {
	return appendAA(dst, 'F', path, "", mode, 0, data, xattrs, 0)
}

// AppendLink appends a symlink entry to an Apple Archive stream.
func AppendLink(dst []byte, path, target string, mode uint32) []byte {
	return appendAA(dst, 'L', path, target, mode, 0, nil, nil, 0)
}

// AppendHardlink appends a hard-link entry that shares cluster id.
func AppendHardlink(dst []byte, path string, mode uint32, hlc uint64) []byte {
	return appendAA(dst, 'F', path, "", mode, hlc, nil, nil, 0)
}

func appendAA(dst []byte, kind byte, path, link string, mode uint32, hlc uint64, data []byte, xattrs map[string][]byte, _ int) []byte {
	var fields []byte
	fields = append(fields, "TYP1"...)
	fields = append(fields, kind)
	fields = appendString(fields, "PAT", path)
	fields = appendUint(fields, "UID", 0)
	fields = appendUint(fields, "GID", 0)
	fields = append(fields, "MOD2"...)
	fields = binary.LittleEndian.AppendUint16(fields, uint16(mode))
	if link != "" {
		fields = appendString(fields, "LNK", link)
	}
	if kind == 'F' && hlc == 0 {
		fields = appendBlob(fields, "DAT", len(data))
	}
	if hlc != 0 {
		fields = append(fields, "HLC8"...)
		fields = binary.LittleEndian.AppendUint64(fields, hlc)
		if data != nil {
			fields = appendBlob(fields, "DAT", len(data))
		}
	}
	var xat []byte
	if len(xattrs) > 0 {
		xat = encodeXAT(xattrs)
		fields = appendBlob(fields, "XAT", len(xat))
	}
	hdr := make([]byte, 6+len(fields))
	copy(hdr[:4], "AA01")
	binary.LittleEndian.PutUint16(hdr[4:], uint16(len(hdr)))
	copy(hdr[6:], fields)
	dst = append(dst, hdr...)
	if kind == 'F' && (hlc == 0 || data != nil) {
		dst = append(dst, data...)
	}
	dst = append(dst, xat...)
	return dst
}

func appendString(dst []byte, key, s string) []byte {
	dst = append(dst, key...)
	dst = append(dst, 'P')
	dst = binary.LittleEndian.AppendUint16(dst, uint16(len(s)))
	return append(dst, s...)
}

func appendUint(dst []byte, key string, v uint8) []byte {
	dst = append(dst, key...)
	dst = append(dst, '1', v)
	return dst
}

func appendBlob(dst []byte, key string, n int) []byte {
	dst = append(dst, key...)
	if n < 1<<16 {
		dst = append(dst, 'A')
		return binary.LittleEndian.AppendUint16(dst, uint16(n))
	}
	dst = append(dst, 'B')
	return binary.LittleEndian.AppendUint32(dst, uint32(n))
}

func encodeXAT(attrs map[string][]byte) []byte {
	var out []byte
	for name, val := range attrs {
		n := 4 + len(name) + 1 + len(val)
		rec := make([]byte, n)
		binary.LittleEndian.PutUint32(rec, uint32(n))
		copy(rec[4:], name)
		copy(rec[4+len(name)+1:], val)
		out = append(out, rec...)
	}
	return out
}

// SampleArchive returns a tiny Sample.app Apple Archive stream.
func SampleArchive() []byte {
	plist := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>com.example.sample</string>
<key>CFBundleShortVersionString</key><string>1.2.3</string>
<key>CFBundleVersion</key><string>123</string>
</dict></plist>
`)
	var raw []byte
	raw = AppendDir(raw, "Sample.app", 0755|0x4000)
	raw = AppendDir(raw, "Sample.app/Contents", 0755|0x4000)
	raw = AppendFile(raw, "Sample.app/Contents/Info.plist", 0644|0x8000, plist, nil)
	raw = AppendDir(raw, "Sample.app/Contents/MacOS", 0755|0x4000)
	raw = appendAA(raw, 'F', "Sample.app/Contents/MacOS/Sample", "", 0755|0x8000, 1, []byte("#!/bin/sh\n"), map[string][]byte{"com.example.note": []byte("aea")}, 0)
	raw = AppendHardlink(raw, "Sample.app/Contents/MacOS/SampleLink", 0755|0x8000, 1)
	raw = AppendLink(raw, "Sample.app/Contents/MacOS/Current", "Sample", 0755|0xa000)
	return raw
}
