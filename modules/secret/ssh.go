// Copyright 2026 The Gitea Authors. All rights reserved.
// SPDX-License-Identifier: MIT

package secret

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"io"
	"strings"

	"golang.org/x/crypto/ssh"
)

const (
	sshPrivateKeyCiphertextPrefix = "gitea-ssh-private-key:v1:"
	sshPrivateKeyAssociatedData   = "gitea:ssh-private-key:v1"
)

// EncryptSSHPrivateKey encrypts an SSH private key using authenticated
// encryption. The versioned format is intentionally separate from the legacy
// secret format so existing encrypted values are not affected.
func EncryptSSHPrivateKey(secretKey, privateKey string) (string, error) {
	if secretKey == "" {
		return "", fmt.Errorf("cannot encrypt SSH private key without SECRET_KEY")
	}
	if privateKey == "" {
		return "", fmt.Errorf("SSH private key is empty")
	}

	key := sha256.Sum256([]byte(secretKey))
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return "", fmt.Errorf("create SSH private key cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("create SSH private key AEAD: %w", err)
	}

	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("generate SSH private key nonce: %w", err)
	}

	ciphertext := gcm.Seal(nonce, nonce, []byte(privateKey), []byte(sshPrivateKeyAssociatedData))
	return sshPrivateKeyCiphertextPrefix + base64.RawStdEncoding.EncodeToString(ciphertext), nil
}

// DecryptSSHPrivateKey decrypts and authenticates a value produced by
// EncryptSSHPrivateKey. Unknown formats and authentication failures are
// rejected; there is deliberately no fallback to legacy secret decryption.
func DecryptSSHPrivateKey(secretKey, encrypted string) (string, error) {
	if secretKey == "" {
		return "", fmt.Errorf("cannot decrypt SSH private key without SECRET_KEY")
	}
	if !strings.HasPrefix(encrypted, sshPrivateKeyCiphertextPrefix) {
		return "", fmt.Errorf("unsupported SSH private key ciphertext format")
	}

	payload, err := base64.RawStdEncoding.DecodeString(strings.TrimPrefix(encrypted, sshPrivateKeyCiphertextPrefix))
	if err != nil {
		return "", fmt.Errorf("decode SSH private key ciphertext: %w", err)
	}

	key := sha256.Sum256([]byte(secretKey))
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return "", fmt.Errorf("create SSH private key cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("create SSH private key AEAD: %w", err)
	}
	if len(payload) < gcm.NonceSize()+gcm.Overhead() {
		return "", fmt.Errorf("SSH private key ciphertext is too short")
	}

	nonce, ciphertext := payload[:gcm.NonceSize()], payload[gcm.NonceSize():]
	plaintext, err := gcm.Open(nil, nonce, ciphertext, []byte(sshPrivateKeyAssociatedData))
	if err != nil {
		return "", fmt.Errorf("authenticate SSH private key ciphertext: %w", err)
	}
	return string(plaintext), nil
}

// GenerateSSHPrivateKey creates an Ed25519 SSH key pair and stores only the
// authenticated-encrypted OpenSSH private key. The public key and SHA-256
// fingerprint are returned for display and registration at the remote host.
func GenerateSSHPrivateKey(secretKey, comment string) (encryptedPrivateKey, publicKey, fingerprint string, err error) {
	if secretKey == "" {
		return "", "", "", fmt.Errorf("cannot generate SSH identity without configured SECRET_KEY")
	}

	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", "", "", fmt.Errorf("generate Ed25519 SSH key: %w", err)
	}
	signer, err := ssh.NewSignerFromKey(privateKey)
	if err != nil {
		return "", "", "", fmt.Errorf("create SSH signer: %w", err)
	}
	privateKeyPEM, err := ssh.MarshalPrivateKey(privateKey, strings.TrimSpace(comment))
	if err != nil {
		return "", "", "", fmt.Errorf("marshal OpenSSH private key: %w", err)
	}
	privateKeyBytes := pem.EncodeToMemory(privateKeyPEM)
	if len(privateKeyBytes) == 0 {
		return "", "", "", fmt.Errorf("encode OpenSSH private key")
	}
	encryptedPrivateKey, err = EncryptSSHPrivateKey(secretKey, string(privateKeyBytes))
	if err != nil {
		return "", "", "", err
	}

	return encryptedPrivateKey, string(ssh.MarshalAuthorizedKey(signer.PublicKey())), ssh.FingerprintSHA256(signer.PublicKey()), nil
}
