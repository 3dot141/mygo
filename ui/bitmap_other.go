//go:build !darwin

package ui

import "github.com/egoist/mygo/internal/scene"

const darwinColorManaged = false

func decodeImageColorManaged([]byte) (*scene.Image, bool) {
	return nil, false
}

func decodeImageColorManagedScaled([]byte, int) (*scene.Image, bool) {
	return nil, false
}
