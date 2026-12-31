package ui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/internal/platform"
	"github.com/egoist/mygo/style"
)

// TestTouchTapButtonWithOpenKeyboardDoesNotSwallowClick mirrors iOS where
// blurring a text input immediately triggers keyboardWillHide -> SetInsets
// shrinking bottom padding by ~300pt. Tapping any clickable button (both
// non-focusable Row and focusable Button) must fire OnClick on the first tap
// before focus leaves the text input.
func TestTouchTapButtonWithOpenKeyboardDoesNotSwallowClick(t *testing.T) {
	for _, focusable := range []bool{false, true} {
		name := "non_focusable_row"
		if focusable {
			name = "focusable_button"
		}
		t.Run(name, func(t *testing.T) {
			draft := NewSignal("hello")
			clicks := 0
			blurs := 0
			var tt *Tester

			tt = NewTester(func() {
				Column().Style(
					style.Width(style.Fill), style.Height(style.Fill),
					style.Justify(style.End), style.Gap(8), style.Padding(8),
				).Children(func() {
					Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
						TextInput(draft).Label("Message").Style(style.Grow(1), style.Height(40)).OnFocus(func(on bool) {
							if !on {
								blurs++
								// Mirror iOS resignFirstResponder -> keyboardWillHide shrinking bottom inset immediately.
								tt.e.setInsets(platform.Insets{Top: 59, Bottom: 34})
							}
						})
						if focusable {
							Button("Send").Style(style.Width(72), style.Height(40)).OnClick(func() {
								clicks++
							})
						} else {
							Row().Role(RoleButton).Label("Send").Style(style.Width(72), style.Height(40)).OnClick(func() {
								clicks++
							}).Children(func() { Text("Send") })
						}
					})
				})
			}, 390, 640)
			defer tt.Close()

			// Simulate iOS keyboard open.
			tt.SetInsets(59, 0, 300, 0)
			tt.Focus("Message")
			tt.Frame()
			if !tt.Focused("Message") {
				t.Fatalf("expected Message focused")
			}

			r, ok := tt.Find("Send")
			if !ok {
				t.Fatalf("Send button not found")
			}
			pt := Point{X: r.X + r.W/2, Y: r.Y + r.H/2}

			// FingerDown must NOT blur and drop the keyboard mid-tap.
			tt.FingerDown(pt)
			if blurs != 0 {
				t.Fatalf("expected no blur on FingerDown, got blurs=%d", blurs)
			}
			// FingerUp fires OnClick on the very first tap, then blurs cleanly.
			tt.FingerUp(pt)
			if clicks != 1 {
				t.Fatalf("expected Send OnClick to fire on first tap, got clicks=%d", clicks)
			}
			if blurs != 1 {
				t.Fatalf("expected Message to blur after Send tap, got blurs=%d", blurs)
			}
		})
	}
}

func TestTouchTapOutsideTextInputStillDismissesImmediately(t *testing.T) {
	draft := NewSignal("hello")
	blurs := 0
	tt := NewTester(func() {
		Column().Style(
			style.Width(style.Fill), style.Height(style.Fill),
			style.Justify(style.End), style.Padding(8),
		).Children(func() {
			TextInput(draft).Label("Message").Style(style.Width(style.Fill), style.Height(40)).OnFocus(func(on bool) {
				if !on {
					blurs++
				}
			})
		})
	}, 390, 640)
	defer tt.Close()

	tt.SetInsets(59, 0, 300, 0)
	tt.Focus("Message")
	tt.Frame()

	// Tapping empty space above the composer defers blur until FingerUp (liftFocus)
	// so panning does not prematurely hide the keyboard, while a tap still dismisses it.
	tt.FingerDown(Point{X: 195, Y: 100})
	if blurs != 0 {
		t.Fatalf("expected liftFocus to hold focus on FingerDown, got blurs=%d", blurs)
	}
	tt.FingerUp(Point{X: 195, Y: 100})
	if blurs != 1 {
		t.Fatalf("expected tap on empty space to blur on FingerUp, got blurs=%d", blurs)
	}
}

func TestTouchTapNearButtonInsideRouterWithOpenKeyboardFiresOnFirstTap(t *testing.T) {
	draft := NewSignal("hello")
	clicks := 0
	blurs := 0
	var tt *Tester
	r := NewRouter("/chat")

	tt = NewTester(func() {
		r.View(func(rt *Route) {
			rt.Page().Style(style.Width(style.Fill), style.Height(style.Fill))
			Column().Style(
				style.Width(style.Fill), style.Height(style.Fill),
				style.Justify(style.End), style.Padding(8, 14, 12, 14),
			).Children(func() {
				Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
					TextInput(draft).Label("Message").Style(style.Grow(1), style.Height(40)).OnFocus(func(on bool) {
						if !on {
							blurs++
							tt.e.setInsets(platform.Insets{Top: 59, Bottom: 34})
						}
					})
					Row().Role(RoleButton).Label("Send").Style(style.Width(36), style.Height(36)).OnClick(func() {
						clicks++
					}).Children(func() { Text("Send") })
				})
			})
		})
	}, 390, 640)
	defer tt.Close()

	tt.SetInsets(59, 0, 300, 0)
	tt.Focus("Message")
	tt.Frame()

	sendRect, ok := tt.Find("Send")
	if !ok {
		t.Fatalf("Send button not found")
	}
	// Tap 6pt outside the right edge of the 36x36 Send button (inside the card's 14pt right padding).
	// Router's page container has TabStop(false), which must NOT break nearestPressable aiming.
	nearPt := Point{X: sendRect.X + sendRect.W + 6, Y: sendRect.Y + sendRect.H/2}
	tt.FingerDown(nearPt)
	if blurs != 0 {
		t.Fatalf("near-Send FingerDown inside Router must aim onto Send and not blur, got blurs=%d", blurs)
	}
	tt.FingerUp(nearPt)
	if clicks != 1 {
		t.Fatalf("expected near-Send tap inside Router to fire OnClick on first tap, got clicks=%d", clicks)
	}
	if blurs != 1 {
		t.Fatalf("expected Message to blur after Send tap, got blurs=%d", blurs)
	}
}

func TestTouchTapSendCommitsActiveIMECompositionBeforeClick(t *testing.T) {
	draft := NewSignal("")
	sentText := ""
	clicks := 0
	var tt *Tester

	tt = NewTester(func() {
		Column().Style(
			style.Width(style.Fill), style.Height(style.Fill),
			style.Justify(style.End), style.Padding(8),
		).Children(func() {
			Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
				TextInput(draft).Label("Message").Style(style.Grow(1), style.Height(40)).OnFocus(func(on bool) {
					if !on {
						tt.e.setInsets(platform.Insets{Top: 59, Bottom: 34})
					}
				})
				Row().Role(RoleButton).Label("Send").Style(style.Width(44), style.Height(44)).OnClick(func() {
					if draft.Peek() == "" {
						return
					}
					sentText = draft.Peek()
					clicks++
					draft.Set("")
				}).Children(func() { Text("Send") })
			})
		})
	}, 390, 640)
	defer tt.Close()

	tt.SetInsets(59, 0, 300, 0)
	tt.Focus("Message")
	tt.Frame()

	// Simulate iOS Pinyin IME marked text (not yet committed).
	client := tt.TextInputState().Client
	if client == nil {
		t.Fatalf("expected active TextInputClient")
	}
	client.SetMarkedText(nil, "你好", platform.TextRange{Start: 2, End: 2})
	tt.Frame()
	if draft.Peek() != "" {
		t.Fatalf("expected uncommitted marked text not yet in draft, got %q", draft.Peek())
	}

	sendRect, ok := tt.Find("Send")
	if !ok {
		t.Fatalf("Send button not found")
	}
	pt := Point{X: sendRect.X + sendRect.W/2, Y: sendRect.Y + sendRect.H/2}
	tt.FingerDown(pt)
	tt.FingerUp(pt)
	tt.Frame()

	if clicks != 1 || sentText != "你好" {
		t.Fatalf("expected first tap on Send to commit IME composition and send '你好', got clicks=%d sentText=%q", clicks, sentText)
	}
}

func TestTouchTapRimOfPressedScaleButtonFiresOnFirstTap(t *testing.T) {
	draft := NewSignal("hi")
	clicks := 0
	var tt *Tester

	tt = NewTester(func() {
		Column().Style(
			style.Width(style.Fill), style.Height(style.Fill),
			style.Justify(style.End), style.Padding(8),
		).Children(func() {
			Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
				TextInput(draft).Label("Message").Style(style.Grow(1), style.Height(40))
				Row().Role(RoleButton).Label("Send").Style(
					style.Width(36), style.Height(36),
					style.Pressed(style.Scale(0.92)),
				).OnClick(func() {
					clicks++
				}).Children(func() { Text("Send") })
			})
		})
	}, 390, 640)
	defer tt.Close()

	tt.SetInsets(59, 0, 300, 0)
	tt.Focus("Message")
	tt.Frame()

	r, ok := tt.Find("Send")
	if !ok {
		t.Fatalf("Send button not found")
	}
	// Tap 0.5pt inside the right edge; Pressed(Scale(0.92)) shrinks each side by 1.44pt.
	rimPt := Point{X: r.X + r.W - 0.5, Y: r.Y + r.H/2}
	tt.FingerDown(rimPt)
	tt.Frame() // Apply Pressed(Scale(0.92)) while finger is held
	tt.FingerUp(rimPt)
	tt.Frame()

	if clicks != 1 {
		t.Fatalf("expected rim tap on Pressed(Scale(0.92)) button to fire OnClick, got clicks=%d", clicks)
	}
}

func TestTouchTapButtonWhileTextFocusedDoesNotShowEditMenu(t *testing.T) {
	t.Run("keep_focus_button", func(t *testing.T) {
		draft := NewSignal("hello")
		clicks := 0
		tt := NewTester(func() {
			Column().Style(
				style.Width(style.Fill), style.Height(style.Fill),
				style.Justify(style.End), style.Padding(8),
			).Children(func() {
				Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
					TextInput(draft).Label("Message").Style(style.Grow(1), style.Height(40))
					Row().KeepFocus().Role(RoleButton).Label("KeepAction").Style(style.Width(44), style.Height(40)).OnClick(func() {
						clicks++
					}).Children(func() { Text("Act") })
				})
			})
		}, 390, 640)
		defer tt.Close()

		tt.Focus("Message")
		tt.Frame()

		r, ok := tt.Find("KeepAction")
		if !ok {
			t.Fatalf("KeepAction button not found")
		}
		pt := Point{X: r.X + r.W/2, Y: r.Y + r.H/2}
		tt.FingerDown(pt)
		tt.Advance(50 * time.Millisecond)
		tt.FingerUp(pt)
		tt.Advance(16 * time.Millisecond)

		if clicks != 1 {
			t.Fatalf("expected KeepAction click, got %d", clicks)
		}
		if !tt.Focused("Message") {
			t.Fatalf("expected Message to keep focus")
		}
		if menu, _ := tt.EditMenu(); menu != nil {
			t.Fatalf("expected no edit menu after tapping KeepFocus button, got %q", menu)
		}
	})

	t.Run("send_slide_off_does_not_popup_edit_menu", func(t *testing.T) {
		draft := NewSignal("hello")
		clicks := 0
		tt := NewTester(func() {
			Column().Style(
				style.Width(style.Fill), style.Height(style.Fill),
				style.Justify(style.End), style.Padding(8),
			).Children(func() {
				Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
					TextInput(draft).Label("Message").Style(style.Grow(1), style.Height(40))
					Row().Role(RoleButton).Label("Send").Style(style.Width(36), style.Height(36)).OnClick(func() {
						clicks++
					}).Children(func() { Text("Send") })
				})
			})
		}, 390, 640)
		defer tt.Close()

		tt.SetInsets(59, 0, 300, 0)
		tt.Focus("Message")
		tt.Frame()

		r, ok := tt.Find("Send")
		if !ok {
			t.Fatalf("Send button not found")
		}
		// Press near right rim, slide 4pt outside (below touch slop so not panning,
		// but outside hitPressed so deferred focus does not blur).
		downPt := Point{X: r.X + r.W - 2, Y: r.Y + r.H/2}
		upPt := Point{X: r.X + r.W + 4, Y: r.Y + r.H/2}
		tt.FingerDown(downPt)
		tt.FingerMove(upPt)
		tt.FingerUp(upPt)
		tt.Advance(16 * time.Millisecond)

		if clicks != 0 {
			t.Fatalf("expected slide-off not to click Send, got %d", clicks)
		}
		if menu, _ := tt.EditMenu(); menu != nil {
			t.Fatalf("expected no edit menu after sliding off Send button, got %q", menu)
		}
	})

	t.Run("send_button_refocus_does_not_popup_edit_menu", func(t *testing.T) {
		draft := NewSignal("hello")
		clicks := 0
		var inputEl Element
		tt := NewTester(func() {
			Column().Style(
				style.Width(style.Fill), style.Height(style.Fill),
				style.Justify(style.End), style.Padding(8),
			).Children(func() {
				Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
					inputEl = TextInput(draft).Label("Message").Style(style.Grow(1), style.Height(40))
					Row().Role(RoleButton).Label("Send").Style(style.Width(44), style.Height(40)).OnClick(func() {
						clicks++
						inputEl.Focus()
					}).Children(func() { Text("Send") })
				})
			})
		}, 390, 640)
		defer tt.Close()

		tt.SetInsets(59, 0, 300, 0)
		tt.Focus("Message")
		tt.Frame()

		r, ok := tt.Find("Send")
		if !ok {
			t.Fatalf("Send button not found")
		}
		pt := Point{X: r.X + r.W/2, Y: r.Y + r.H/2}
		tt.FingerDown(pt)
		tt.Advance(50 * time.Millisecond)
		tt.FingerUp(pt)
		tt.Advance(16 * time.Millisecond)

		if clicks != 1 {
			t.Fatalf("expected Send click, got %d", clicks)
		}
		if menu, _ := tt.EditMenu(); menu != nil {
			t.Fatalf("expected no edit menu after tapping Send button, got %q", menu)
		}
	})

	t.Run("tap_thumbnail_opens_modal_and_dismisses_edit_menu", func(t *testing.T) {
		draft := NewSignal("hello")
		lightboxOpen := NewSignal(false)
		tt := NewTester(func() {
			Column().Style(
				style.Width(style.Fill), style.Height(style.Fill),
				style.Justify(style.End), style.Padding(8), style.Gap(8),
			).Children(func() {
				Box().Role(RoleButton).Label("Thumb1").Style(style.Width(78), style.Height(60)).OnClick(func() {
					lightboxOpen.Set(true)
				})
				TextInput(draft).Label("Message").Style(style.Width(style.Fill), style.Height(40))
			})
			Show(lightboxOpen, func() {
				Overlay(func() {
					Box().Label("Lightbox").Focusable().Modal().AutoFocus().Style(
						style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0),
					)
				})
			})
		}, 390, 640)
		defer tt.Close()

		tt.SetInsets(59, 0, 300, 0)
		tt.Focus("Message")
		tt.Frame()

		// Tap twice on input to bring up the edit menu first.
		ir, ok := tt.Find("Message")
		if !ok {
			t.Fatalf("Message not found")
		}
		ipt := Point{X: ir.X + 20, Y: ir.Y + ir.H/2}
		tt.FingerDown(ipt)
		tt.FingerUp(ipt)
		tt.Advance(20 * time.Millisecond)

		// Now tap the image thumbnail -> opens modal Lightbox, leaves text input focus, and hides edit menu.
		tr, ok := tt.Find("Thumb1")
		if !ok {
			t.Fatalf("Thumb1 not found")
		}
		tpt := Point{X: tr.X + tr.W/2, Y: tr.Y + tr.H/2}
		tt.FingerDown(tpt)
		tt.Advance(30 * time.Millisecond)
		tt.FingerUp(tpt)
		tt.Advance(20 * time.Millisecond)

		if !lightboxOpen.Peek() {
			t.Fatalf("expected lightbox to open on thumbnail tap")
		}
		if tt.Focused("Message") {
			t.Fatalf("expected Message text input to lose focus when Lightbox opens")
		}
		if menu, _ := tt.EditMenu(); menu != nil {
			t.Fatalf("expected edit menu dismissed when opening Lightbox, got %q", menu)
		}
	})
}
