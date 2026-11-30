package api

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
)

// seal encrypts a secret (access tokens, webhook secrets) for storage.
func (a *API) seal(plain string) (string, error) {
	gcm, err := a.gcm()
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(gcm.Seal(nonce, nonce, []byte(plain), []byte("bugsentry-secret"))), nil
}

// open decrypts a value produced by seal.
func (a *API) open(sealed string) (string, error) {
	gcm, err := a.gcm()
	if err != nil {
		return "", err
	}
	raw, err := base64.StdEncoding.DecodeString(sealed)
	if err != nil || len(raw) < gcm.NonceSize() {
		return "", errors.New("corrupt secret")
	}
	plain, err := gcm.Open(nil, raw[:gcm.NonceSize()], raw[gcm.NonceSize():], []byte("bugsentry-secret"))
	if err != nil {
		return "", errors.New("secret can't be decrypted (was BUGSENTRY_SECRET changed?)")
	}
	return string(plain), nil
}

func (a *API) gcm() (cipher.AEAD, error) {
	key := sha256.Sum256(append([]byte("bugsentry-at-rest|"), a.secret...))
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}
