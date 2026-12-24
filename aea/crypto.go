package aea

import (
	"crypto/ecdsa"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/x509"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"fmt"
)

func hkdfSHA256(secret, salt []byte, info string, n int) ([]byte, error) {
	return hkdf.Key(sha256.New, secret, salt, info, n)
}

func hmacAD(key, data, ad []byte) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write(ad)
	mac.Write(data)
	var n [8]byte
	binary.LittleEndian.PutUint64(n[:], uint64(len(ad)))
	mac.Write(n[:])
	return mac.Sum(nil)
}

func hmacEqual(key, data, ad, want []byte) bool {
	return hmac.Equal(hmacAD(key, data, ad), want)
}

func profile0MainKey(enc, salt, pub []byte) ([]byte, error) {
	info := make([]byte, 0, 7+4+len(pub))
	info = append(info, "AEA_AMK"...)
	info = binary.LittleEndian.AppendUint32(info, 0)
	info = append(info, pub...)
	return hkdfSHA256(enc, salt, string(info), 32)
}

func clusterKey(amk []byte, index uint32) ([]byte, error) {
	info := append([]byte("AEA_CK"), 0, 0, 0, 0)
	binary.LittleEndian.PutUint32(info[6:], index)
	return hkdfSHA256(amk, nil, string(info), 32)
}

func clusterHeaderKey(ck []byte) ([]byte, error) {
	return hkdfSHA256(ck, nil, "AEA_CHEK", 32)
}

func segmentKey(ck []byte, index uint32) ([]byte, error) {
	info := append([]byte("AEA_SK"), 0, 0, 0, 0)
	binary.LittleEndian.PutUint32(info[6:], index)
	return hkdfSHA256(ck, nil, string(info), 32)
}

func paddingKey(amk []byte) ([]byte, error) {
	return hkdfSHA256(amk, nil, "AEA_PAK", 32)
}

func rootHeaderKey(amk []byte) ([]byte, error) {
	return hkdfSHA256(amk, nil, "AEA_RHEK", 32)
}

func parseCertChain(auth []byte) (*x509.Certificate, []byte, error) {
	entries, err := parseAuthData(auth)
	if err != nil {
		return nil, nil, err
	}
	pemBytes := entries["com.apple.ias.signature.certificate-chain"]
	if len(pemBytes) == 0 {
		return nil, nil, errors.New("aea: missing certificate chain")
	}
	var leaf *x509.Certificate
	rest := pemBytes
	for {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			break
		}
		if block.Type != "CERTIFICATE" {
			continue
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, nil, fmt.Errorf("aea: certificate: %w", err)
		}
		if leaf == nil {
			leaf = cert
		}
	}
	if leaf == nil {
		return nil, nil, errors.New("aea: certificate chain is empty")
	}
	pub, ok := leaf.PublicKey.(*ecdsa.PublicKey)
	if !ok {
		return nil, nil, errors.New("aea: signing key is not ECDSA")
	}
	raw, err := pub.Bytes()
	if err != nil {
		return nil, nil, err
	}
	if len(raw) != 65 || raw[0] != 4 {
		return nil, nil, errors.New("aea: signing key is not uncompressed P-256")
	}
	return leaf, raw, nil
}

func parseAuthData(auth []byte) (map[string][]byte, error) {
	out := map[string][]byte{}
	for len(auth) > 0 {
		if len(auth) < 4 {
			return nil, errors.New("aea: truncated auth data")
		}
		n := int(binary.LittleEndian.Uint32(auth))
		if n < 5 || n > len(auth) {
			return nil, errors.New("aea: bad auth data entry")
		}
		entry := auth[:n]
		auth = auth[n:]
		keyEnd := -1
		for i := 4; i < len(entry); i++ {
			if entry[i] == 0 {
				keyEnd = i
				break
			}
		}
		if keyEnd < 0 {
			return nil, errors.New("aea: auth data key is not terminated")
		}
		out[string(entry[4:keyEnd])] = append([]byte(nil), entry[keyEnd+1:]...)
	}
	return out, nil
}

func verifyPrologueSignature(prologue []byte, sigOff int, cert *x509.Certificate) error {
	if sigOff < 0 || sigOff+sigSize > len(prologue) {
		return errors.New("aea: truncated signature")
	}
	sig, err := derSignature(prologue[sigOff : sigOff+sigSize])
	if err != nil {
		return err
	}
	hashed := append([]byte(nil), prologue...)
	for i := sigOff; i < sigOff+sigSize; i++ {
		hashed[i] = 0
	}
	sum := sha256.Sum256(hashed)
	pub, ok := cert.PublicKey.(*ecdsa.PublicKey)
	if !ok {
		return errors.New("aea: signing key is not ECDSA")
	}
	if !ecdsa.VerifyASN1(pub, sum[:], sig) {
		return errors.New("aea: prologue signature mismatch")
	}
	return nil
}

func derSignature(field []byte) ([]byte, error) {
	if len(field) < 2 || field[0] != 0x30 {
		return nil, errors.New("aea: signature is not DER")
	}
	n := int(field[1])
	hdr := 2
	if n&0x80 != 0 {
		count := n & 0x7f
		if count == 0 || count > 2 || 2+count > len(field) {
			return nil, errors.New("aea: bad signature length")
		}
		n = 0
		for i := 0; i < count; i++ {
			n = n<<8 | int(field[2+i])
		}
		hdr = 2 + count
	}
	if hdr+n > len(field) || hdr+n > sigSize {
		return nil, errors.New("aea: truncated signature")
	}
	return field[:hdr+n], nil
}
