package ui

import (
	"time"

	"github.com/egoist/mygo/internal/platform"
)

// NativeActionSheetAction describes one button in a native system action sheet.
type NativeActionSheetAction = platform.NativeActionSheetAction

// NativeActionSheetSpec configures a native system action sheet / confirmation dialog.
type NativeActionSheetSpec struct {
	Title    string
	Message  string
	Cancel   string
	Actions  []NativeActionSheetAction
	AnchorID int  // optional NativeMenu anchor ID; auto-detected when 0 and triggered from a NativeMenu item
	Anchor   Rect // optional DIP rect in surface when AnchorID == 0
}

type nativeActionSheetHost interface {
	nativeActionSheetSupported() bool
	showNativeActionSheet(spec platform.NativeActionSheetSpec, cb func(index int))
}

func (h *windowHost) nativeActionSheetSupported() bool {
	s, ok := h.conn.Surface.(platform.NativeActionSheetSurface)
	return ok && s.NativeActionSheetSupported()
}

func (h *windowHost) showNativeActionSheet(spec platform.NativeActionSheetSpec, cb func(index int)) {
	if s, ok := h.conn.Surface.(platform.NativeActionSheetSurface); ok {
		s.ShowNativeActionSheet(spec, cb)
	}
}

// NativeActionSheetSupported reports whether the current window surface
// presents native system action sheets (true on iOS: UIAlertController .actionSheet).
func (c *Context) NativeActionSheetSupported() bool {
	if c == nil || c.e == nil {
		return false
	}
	h, ok := c.e.host.(nativeActionSheetHost)
	return ok && h.nativeActionSheetSupported()
}

// ShowNativeActionSheet presents a native system action sheet / confirmation
// dialog when supported by the surface. When AnchorID is 0 and Anchor is empty,
// it automatically inherits the NativeMenu anchor that just invoked the action
// so iOS 26+ morphs the Liquid Glass confirmation popover directly from that
// trigger button. Returns false when unsupported.
func (c *Context) ShowNativeActionSheet(spec NativeActionSheetSpec, cb func(index int)) bool {
	if c == nil || c.e == nil {
		return false
	}
	h, ok := c.e.host.(nativeActionSheetHost)
	if !ok || !h.nativeActionSheetSupported() {
		return false
	}
	e := c.e
	anchorID := spec.AnchorID
	if anchorID == 0 && spec.Anchor.Empty() {
		if nm, _ := e.nativeMenus.(*nativeMenus); nm != nil {
			anchorID = nm.takeRecentAnchor(400 * time.Millisecond)
		}
	}
	pSpec := platform.NativeActionSheetSpec{
		Title:    spec.Title,
		Message:  spec.Message,
		Cancel:   spec.Cancel,
		Actions:  spec.Actions,
		AnchorID: anchorID,
		Anchor:   rectF(spec.Anchor),
	}
	h.showNativeActionSheet(pSpec, func(idx int) {
		defer e.wake()
		if cb != nil {
			defer c.enter()()
			cb(idx)
		}
	})
	return true
}
