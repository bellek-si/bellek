package api_test

import (
	"testing"

	"github.com/bellek-si/bellek/api"
	"github.com/stretchr/testify/require"
)

func TestSyncedMemory(t *testing.T) {
	for source, want := range map[any]bool{"claudeMemory": true, "ompMemory": true, "import": false, "": false, 3: false} {
		require.Equal(t, want, api.SyncedMemory(map[string]any{"source": source}), source)
	}
	require.False(t, api.SyncedMemory(nil))
}
