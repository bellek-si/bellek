package api

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSealKeyOpensOnlyWithItsPrivateKey(t *testing.T) {
	pub, priv, err := NewSealKeys()
	require.NoError(t, err)
	secret := KeyPrefix + "abcdefgh"

	sealed, err := SealKey(EncodeSealKey(pub), secret)
	require.NoError(t, err)
	require.NotContains(t, sealed, secret)

	got, err := OpenKey(sealed, pub, priv)
	require.NoError(t, err)
	require.Equal(t, secret, got)

	otherPub, otherPriv, err := NewSealKeys()
	require.NoError(t, err)
	_, err = OpenKey(sealed, otherPub, otherPriv)
	require.Error(t, err)
}

func TestSealKeyRefusesABadPublicKey(t *testing.T) {
	for _, bad := range []string{"", "short", "not base64 !!", EncodeSealKey(&[32]byte{}) + "AA"} {
		_, err := SealKey(bad, KeyPrefix+"x")
		require.Error(t, err, bad)
	}
}

func TestOpenKeyRefusesWhatIsNotAKey(t *testing.T) {
	pub, priv, err := NewSealKeys()
	require.NoError(t, err)

	_, err = OpenKey("not base64 !!", pub, priv)
	require.Error(t, err)

	sealed, err := SealKey(EncodeSealKey(pub), "no prefix")
	require.NoError(t, err)
	_, err = OpenKey(sealed, pub, priv)
	require.Error(t, err)
}
