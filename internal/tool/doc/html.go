package doc

import (
	"strings"
	"sync"

	"golang.org/x/net/html"
)

// ExtractHTML extracts the title and visible text from HTML, skipping script/style/noscript.
func ExtractHTML(input string) (string, string, error) {
	parsed, err := html.Parse(strings.NewReader(input))
	if err != nil {
		return "", "", err
	}
	var title, text strings.Builder
	var walk func(*html.Node, bool)
	walk = func(n *html.Node, inTitle bool) {
		if n.Type == html.ElementNode && (n.Data == "script" || n.Data == "style" || n.Data == "noscript") {
			return
		}
		inTitle = inTitle || n.Type == html.ElementNode && n.Data == "title"
		if n.Type == html.TextNode {
			if inTitle {
				title.WriteString(n.Data)
			} else {
				text.WriteString(n.Data)
				text.WriteByte(' ')
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c, inTitle)
		}
	}
	walk(parsed, false)
	return strings.TrimSpace(title.String()), text.String(), nil
}

type boundedBuffer struct {
	mu        sync.Mutex
	buf       strings.Builder
	limit     int
	truncated bool
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	remaining := b.limit - b.buf.Len()
	if remaining <= 0 {
		b.truncated = true
		return len(p), nil
	}
	if len(p) > remaining {
		b.buf.Write(p[:remaining])
		b.truncated = true
		return len(p), nil
	}
	b.buf.Write(p)
	return len(p), nil
}

func (b *boundedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
