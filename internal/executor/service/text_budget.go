package service

import (
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/tiktoken-go/tokenizer/codec"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

// Only the executor needs the vocabulary. Share one offline codec across
// workspaces, and leave it unloaded when no caller requests a token budget.
var outputCodec = sync.OnceValue(codec.NewO200kBase)

// textPrefix returns a contiguous UTF-8 prefix. Count the actual text, not
// JSON framing or truncation notices. A BPE token can end inside a rune.
func textPrefix(text string, lines, tokens int) (string, error) {
	if lines > 0 {
		pos := 0
		for i := 0; i < lines; i++ {
			idx := strings.IndexByte(text[pos:], '\n')
			if idx < 0 {
				pos = len(text)
				break
			}
			pos += idx + 1
			if pos == len(text) {
				break
			}
		}
		text = text[:pos]
	}
	if tokens == 0 || len(text) <= tokens {
		return text, nil
	}
	enc := outputCodec()
	// For a small budget on a large page, grow a sample until it contains
	// enough tokens. The byte window only bounds work, never the token count.
	var pieces []string
	for window := max(512, tokens); ; window *= 2 {
		sample := text
		if window < len(text) {
			end := window
			for !utf8.RuneStart(text[end]) {
				end--
			}
			sample = text[:end]
		}
		var err error
		_, pieces, err = enc.Encode(sample)
		if err != nil {
			return "", err
		}
		if len(pieces) > tokens {
			break
		}
		if len(sample) == len(text) {
			return text, nil
		}
	}
	end := 0
	for _, piece := range pieces[:tokens] {
		end += len(piece)
	}
	// Removing trailing context can change the last merge. Verify the
	// standalone prefix after backing up to a complete character.
	for end > 0 {
		for end > 0 && !utf8.RuneStart(text[end]) {
			end--
		}
		count, err := enc.Count(text[:end])
		if err != nil {
			return "", err
		}
		if count <= tokens {
			return text[:end], nil
		}
		end--
	}
	return "", nil
}

func limitTextPage(page sandbox.TextPage, q sandbox.TextRange) (sandbox.TextPage, error) {
	prefix, err := textPrefix(page.Content, q.MaxLines, q.MaxTokens)
	if err != nil {
		return sandbox.TextPage{}, err
	}
	if len(prefix) == len(page.Content) {
		return page, nil
	}
	if prefix == "" {
		return sandbox.TextPage{}, sandbox.BadRequest("max_tokens is too small for the first character")
	}
	page.Content = prefix
	page.NextByte = page.StartByte + len(prefix)
	page.EndLine = page.StartLine + strings.Count(prefix, "\n")
	if strings.HasSuffix(prefix, "\n") {
		page.EndLine--
	}
	return page, nil
}
