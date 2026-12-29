package richtext

import "testing"

// TestDocumentLinkEndsWithLine checks that typing at the end of a line
// linked whole, its newline too, doesn't continue the link.
func TestDocumentLinkEndsWithLine(t *testing.T) {
	d := NewDocument(NewText("abc\nxyz"))
	d.SetSelection(0, 4)
	d.SetLink("u")
	d.SetSelection(3, 3)
	if l := d.TypingAttributes().Link; l != "" {
		t.Fatalf("typing link %q", l)
	}
}

// TestDocumentFormattingFromNewline checks the formats of a selection
// that starts at a newline: those of the runes after it.
func TestDocumentFormattingFromNewline(t *testing.T) {
	d := NewDocument(TextOf(Paragraph{Runs: []Run{{Text: "plain"}}}, Paragraph{Runs: []Run{{Text: "BOLD", Attributes: Attributes{Weight: 700}}}}))
	d.SetSelection(5, 10)
	if f := d.Formatting(); f.Bold != FormatOn {
		t.Fatalf("bold %v", f.Bold)
	}
	d.ToggleBold()
	if d.Text().AttributesAt(7).Bold() {
		t.Fatal("⌘B didn't take bold off")
	}
}

// TestDocumentInsertLeavesCaret checks that inserting over a selection
// leaves the caret after what was inserted, as typing and pasting do.
func TestDocumentInsertLeavesCaret(t *testing.T) {
	d := NewDocument(NewText("hello world"))
	d.SetSelection(6, 11)
	d.InsertText("there")
	if a, c := d.Selection(); a != 11 || c != 11 {
		t.Fatalf("InsertText: selection %d, %d", a, c)
	}
	d.SetSelection(0, 1)
	d.Insert(NewText("A\nB"))
	if a, c := d.Selection(); a != 3 || c != 3 {
		t.Fatalf("Insert: selection %d, %d", a, c)
	}
}

// TestDocumentFormatToEnd checks that formatting to the end of the text
// formats what typing gets in a last empty paragraph.
func TestDocumentFormatToEnd(t *testing.T) {
	d := NewDocument(NewText("abc\n"))
	d.SetSelection(0, 4)
	d.ToggleBold()
	d.SetSelection(4, 4)
	if !d.TypingAttributes().Bold() {
		t.Fatal("typing at the end isn't bold")
	}
}

// TestDocumentNoOpSteps checks that commands changing nothing make no
// step of undo, and that a full history keeps its steps through them.
func TestDocumentNoOpSteps(t *testing.T) {
	d := NewDocument(NewText("abc"))
	d.SetSelection(0, 3)
	v := d.Version()
	d.SetLink("")
	d.ToggleChecked(0)
	if d.Version() != v || d.CanUndo() {
		t.Fatalf("version %d → %d, can undo %v", v, d.Version(), d.CanUndo())
	}
	for range 200 {
		d.InsertText("x")
	}
	n := len(d.undo)
	d.Edit(func(*Edit) {})
	if len(d.undo) != n {
		t.Fatalf("undo steps %d → %d", n, len(d.undo))
	}
}

// TestDocumentInsertTextCRLF checks that InsertText takes the newlines of
// other systems as typing does.
func TestDocumentInsertTextCRLF(t *testing.T) {
	d := NewDocument(NewText("ab"))
	d.InsertText("c\r\nd\re")
	if got := d.Text().String(); got != "abc\nd\ne" {
		t.Fatalf("text %q", got)
	}
	if _, c := d.Selection(); c != 7 {
		t.Fatalf("caret at %d, want 7", c)
	}
}

// TestDocumentSetTextKeepHistoryAndJoinEdit checks that view-level transforms
// preserve undo/redo history and JoinEdit merges into the preceding step.
func TestDocumentSetTextKeepHistoryAndJoinEdit(t *testing.T) {
	d := NewDocument(Text{})
	d.InsertText("**hi** ")
	if !d.CanUndo() {
		t.Fatal("expected CanUndo after InsertText")
	}
	// Simulate live-preview collapsing "**hi** " -> bold "hi" + " " without wiping history.
	collapsed := TextOf(Paragraph{Runs: []Run{
		{Text: "hi", Attributes: Attributes{Weight: 700}},
		{Text: " "},
	}})
	d.SetTextKeepHistory(collapsed)
	d.SetSelection(3, 3)
	if !d.CanUndo() {
		t.Fatal("SetTextKeepHistory must preserve undo history")
	}
	// Next edit starts a clean step against the collapsed text.
	d.InsertText("ok")
	if got := d.Text().String(); got != "hi ok" {
		t.Fatalf("after InsertText got %q, want %q", got, "hi ok")
	}
	d.Undo()
	if got := d.Text().String(); got != "hi " {
		t.Fatalf("after 1st Undo got %q, want %q", got, "hi ")
	}
	d.Undo()
	if got := d.Text().String(); got != "" {
		t.Fatalf("after 2nd Undo got %q, want empty", got)
	}
	if !d.CanRedo() {
		t.Fatal("expected CanRedo after Undo")
	}
	d.Redo()
	if got := d.Text().String(); got != "**hi** " {
		t.Fatalf("after 1st Redo got %q, want %q", got, "**hi** ")
	}
	d.Redo()
	if got := d.Text().String(); got != "hi ok" {
		t.Fatalf("after 2nd Redo got %q, want %q", got, "hi ok")
	}

	// JoinEdit merges chip promotion into the typing step so a single Undo reverts both.
	d2 := NewDocument(Text{})
	d2.InsertText("@Bot ")
	d2.JoinEdit(func(e *Edit) {
		e.ReplaceString(0, 4, string(ObjectReplacement), Attributes{})
		e.Select(2, 2)
	})
	d2.Undo()
	if got := d2.Text().String(); got != "" {
		t.Fatalf("JoinEdit single Undo got %q, want empty", got)
	}
	d2.Redo()
	if got := d2.Text().String(); got != string(ObjectReplacement)+" " {
		t.Fatalf("JoinEdit single Redo got %q, want replacement+space", got)
	}
}
