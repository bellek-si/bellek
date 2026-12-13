package api

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"strings"

	"golang.org/x/crypto/nacl/box"
)

// bellek login opens ClientLoginPath on the server with these values in the
// URL fragment, which no server or proxy log ever sees. The page answers on
// the loopback address at ClientLoginCallback.
const (
	ClientLoginPath     = "/client-login"
	ClientLoginCallback = "/callback"
	ClientLoginHost     = "127.0.0.1"

	ClientLoginPort   = "port"
	ClientLoginState  = "state"
	ClientLoginKey    = "key"
	ClientLoginName   = "name"
	ClientLoginSealed = "sealed"
	ClientLoginError  = "error"

	ClientLoginDenied = "denied"

	clientLoginCodeSeparator = "."
)

const sealKeyBytes = 32

var errSealed = errors.New("the sealed key cannot be opened")

func NewSealKeys() (public, private *[sealKeyBytes]byte, err error) {
	return box.GenerateKey(rand.Reader)
}

func EncodeSealKey(public *[sealKeyBytes]byte) string {
	return base64.RawURLEncoding.EncodeToString(public[:])
}

// SealKey hides an API key so that only the holder of the private half of
// publicKey reads it. The server seals, the waiting bellek login opens.
func SealKey(publicKey, secret string) (string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(publicKey)
	if err != nil || len(raw) != sealKeyBytes {
		return "", errors.New("the public key must be 32 bytes in unpadded base64url")
	}
	sealed, err := box.SealAnonymous(nil, []byte(secret), (*[sealKeyBytes]byte)(raw), rand.Reader)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(sealed), nil
}

func OpenKey(sealed string, public, private *[sealKeyBytes]byte) (string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(sealed)
	if err != nil {
		return "", errSealed
	}
	secret, ok := box.OpenAnonymous(nil, raw, public, private)
	if !ok || !strings.HasPrefix(string(secret), KeyPrefix) {
		return "", errSealed
	}
	return string(secret), nil
}

// ClientLoginCode is what the approval page shows for a person to paste into
// the waiting bellek login when the browser cannot reach its loopback address.
func ClientLoginCode(state, sealed string) string {
	return state + clientLoginCodeSeparator + sealed
}

func SplitClientLoginCode(code string) (state, sealed string, ok bool) {
	state, sealed, ok = strings.Cut(strings.TrimSpace(code), clientLoginCodeSeparator)
	return state, sealed, ok && state != "" && sealed != ""
}
