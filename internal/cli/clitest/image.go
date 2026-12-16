package clitest

import (
	"bytes"
	"image"
	"image/png"
	"testing"

	"github.com/stretchr/testify/require"
)

// TinyPNG is an image a screenshot could be.
func TinyPNG(t *testing.T) []byte {
	t.Helper()

	var b bytes.Buffer

	require.NoError(t, png.Encode(&b, image.NewGray(image.Rect(0, 0, 3, 3))))

	return b.Bytes()
}
