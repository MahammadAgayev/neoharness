package buffers

import "math"

// Prompt is the editable region at the end of a chat buffer.
type Prompt struct {
	*Editor
	// Images are the pictures :image put in, by the number of their token.
	Images map[int][]byte
	// sent is the last message that went with images, so taking it back
	// brings them back.
	sent sentImages
}

type sentImages struct {
	text   string
	images map[int][]byte
}

// Clear empties the prompt after its text went to the session.
func (p *Prompt) Clear() { p.Editor, p.Images = promptText(""), nil }

// Sent remembers the images that went with a message.
func (p *Prompt) Sent(text string, images [][]byte) {
	p.sent = sentImages{text: text, images: map[int][]byte{}}
	for i, data := range images {
		p.sent.images[i+1] = data
	}
}

// TakeBack puts a sent message at the cursor again, with its images.
func (p *Prompt) TakeBack(text string) {
	p.SaveUndo()
	p.InsertText(text)
	if p.sent.text == text && len(p.Images) == 0 {
		p.Images = p.sent.images
	}
}

// promptText is an editor on a prompt's text, the cursor at its end. All of
// it shows as source.
func promptText(text string) *Editor {
	e := NewEditor("", text)
	e.Shown, e.ShownTo = 0, math.MaxInt
	e.ToEnd()
	return e
}
