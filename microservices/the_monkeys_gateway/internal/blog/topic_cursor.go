package blog

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strings"
)

const publicTopicCursorPrefix = "tp1_"
const maxPublicTopicCursor = 4096

type topicCursorProtector struct {
	cipher.AEAD
	nonceKey [32]byte
}

// The internal RPC continuation contains search positions of skipped rows. It
// must be authenticated and confidential before crossing the public boundary.
func (asc *BlogServiceClient) topicCursorCipher() (*topicCursorProtector, error) {
	if asc.config == nil || strings.TrimSpace(asc.config.JWT.SecretKey) == "" {
		return nil, errors.New("topic continuation unavailable")
	}
	key := sha256.Sum256([]byte("monkeys/topic-feed/public-cursor/encryption/v1\x00" + asc.config.JWT.SecretKey))
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &topicCursorProtector{
		AEAD:     aead,
		nonceKey: sha256.Sum256([]byte("monkeys/topic-feed/public-cursor/nonce/v1\x00" + asc.config.JWT.SecretKey)),
	}, nil
}

func openTopicCursor(aead cipher.AEAD, value string) (string, error) {
	if len(value) > maxPublicTopicCursor || !strings.HasPrefix(value, publicTopicCursorPrefix) {
		return "", errors.New("invalid topic continuation")
	}
	data, err := base64.RawURLEncoding.Strict().DecodeString(strings.TrimPrefix(value, publicTopicCursorPrefix))
	if err != nil || len(data) < aead.NonceSize()+aead.Overhead() {
		return "", errors.New("invalid topic continuation")
	}
	plaintext, err := aead.Open(nil, data[:aead.NonceSize()], data[aead.NonceSize():], []byte(publicTopicCursorPrefix))
	if err != nil {
		return "", errors.New("invalid topic continuation")
	}
	return string(plaintext), nil
}

func sealTopicCursor(aead *topicCursorProtector, value string) (string, error) {
	// Derive the nonce under an independent key from the complete plaintext.
	// The same position gets a stable public URL; different plaintexts receive
	// computationally independent nonces, including when their scope changes.
	mac := hmac.New(sha256.New, aead.nonceKey[:])
	_, _ = mac.Write([]byte(value))
	nonce := mac.Sum(nil)[:aead.NonceSize()]
	data := aead.Seal(nonce, nonce, []byte(value), []byte(publicTopicCursorPrefix))
	encoded := publicTopicCursorPrefix + base64.RawURLEncoding.EncodeToString(data)
	if len(encoded) > maxPublicTopicCursor {
		return "", errors.New("topic continuation exceeds public bound")
	}
	return encoded, nil
}
