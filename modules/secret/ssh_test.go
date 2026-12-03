// Copyright 2026 The Gitea Authors. All rights reserved.
// SPDX-License-Identifier: MIT

package secret

import (
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

func TestSSHPrivateKeyEncryptionRoundTrip(t *testing.T) {
	const (
		secretKey  = "test-secret-key"
		privateKey = "-----BEGIN OPENSSH PRIVATE KEY-----\ntest private key material\n-----END OPENSSH PRIVATE KEY-----"
	)

	encrypted, err := EncryptSSHPrivateKey(secretKey, privateKey)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(encrypted, sshPrivateKeyCiphertextPrefix) {
		t.Fatalf("encrypted value has no versioned prefix: %q", encrypted)
	}
	if strings.Contains(encrypted, privateKey) {
		t.Fatal("encrypted value contains the plaintext private key")
	}

	decrypted, err := DecryptSSHPrivateKey(secretKey, encrypted)
	if err != nil {
		t.Fatal(err)
	}
	if decrypted != privateKey {
		t.Fatalf("decrypted key does not match original")
	}
}

func TestSSHPrivateKeyEncryptionRejectsTampering(t *testing.T) {
	encrypted, err := EncryptSSHPrivateKey("test-secret-key", "private key")
	if err != nil {
		t.Fatal(err)
	}

	last := encrypted[len(encrypted)-1]
	replacement := byte('A')
	if last == replacement {
		replacement = 'B'
	}
	tampered := encrypted[:len(encrypted)-1] + string(replacement)

	if _, err := DecryptSSHPrivateKey("test-secret-key", tampered); err == nil {
		t.Fatal("expected tampered ciphertext to be rejected")
	}
}

func TestSSHPrivateKeyEncryptionRejectsWrongKeyAndFormat(t *testing.T) {
	encrypted, err := EncryptSSHPrivateKey("correct-key", "private key")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecryptSSHPrivateKey("wrong-key", encrypted); err == nil {
		t.Fatal("expected ciphertext encrypted with another key to be rejected")
	}
	if _, err := DecryptSSHPrivateKey("correct-key", "legacy-ciphertext"); err == nil {
		t.Fatal("expected unknown ciphertext format to be rejected")
	}
}

func TestSSHPrivateKeyEncryptionRejectsEmptyInputs(t *testing.T) {
	if _, err := EncryptSSHPrivateKey("", "private key"); err == nil {
		t.Fatal("expected empty SECRET_KEY to be rejected")
	}
	if _, err := EncryptSSHPrivateKey("secret", ""); err == nil {
		t.Fatal("expected empty private key to be rejected")
	}
	if _, err := DecryptSSHPrivateKey("", "gitea-ssh-private-key:v1:"); err == nil {
		t.Fatal("expected empty SECRET_KEY to be rejected")
	}
}

func TestGenerateSSHPrivateKey(t *testing.T) {
	const secretKey = "test-secret-key"

	encrypted, publicKey, fingerprint, err := GenerateSSHPrivateKey(secretKey, "gitea-test")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(encrypted, "OPENSSH PRIVATE KEY") {
		t.Fatal("encrypted private key contains plaintext PEM data")
	}
	if !strings.HasPrefix(publicKey, "ssh-ed25519 ") {
		t.Fatalf("expected an Ed25519 public key, got %q", publicKey)
	}

	decrypted, err := DecryptSSHPrivateKey(secretKey, encrypted)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.ParsePrivateKey([]byte(decrypted))
	if err != nil {
		t.Fatalf("generated private key cannot be parsed: %v", err)
	}
	parsedPublicKey, _, _, _, err := ssh.ParseAuthorizedKey([]byte(publicKey))
	if err != nil {
		t.Fatalf("generated public key cannot be parsed: %v", err)
	}
	if string(signer.PublicKey().Marshal()) != string(parsedPublicKey.Marshal()) {
		t.Fatal("generated public and private keys do not match")
	}
	if got := ssh.FingerprintSHA256(parsedPublicKey); got != fingerprint {
		t.Fatalf("fingerprint mismatch: got %q, want %q", fingerprint, got)
	}
}

func TestGenerateSSHPrivateKeyRejectsMissingSecretKey(t *testing.T) {
	if _, _, _, err := GenerateSSHPrivateKey("", "gitea-test"); err == nil {
		t.Fatal("expected key generation without configured SECRET_KEY to fail")
	}
}
