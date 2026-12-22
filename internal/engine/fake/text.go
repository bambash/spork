package fake

import (
	"bytes"
	"encoding/json"
	"errors"
	"hash/fnv"
	"strings"
)

// The token counts of the fake engine. One word is one token. A chat
// template and an image add further tokens in a real engine, so they do
// here.
const (
	messageOverhead = 3
	imageTokens     = 256
)

// CountTokens returns the number of tokens that the fake engine counts for a
// text: one for each word.
func CountTokens(text string) int { return len(strings.Fields(text)) }

// Reply is the text that the fake engine answers with, cut into tokens.
type Reply struct {
	// Tokens are the tokens in order. Every token but the first starts with
	// a blank, so the tokens join to the text.
	Tokens []string
	// Truncated is true when the limit cut the reply short.
	Truncated bool
}

// Text returns the whole reply.
func (r Reply) Text() string { return strings.Join(r.Tokens, "") }

// opening is the first sentence of every reply. It tells a person who reads
// a demo that no model wrote the text.
const opening = "This is a pretend reply."

// sentences returns the text that replies are made of.
func sentences() []string {
	return []string{
		"Whisk the roux until it is smooth.",
		"Salt the water before the pasta goes in.",
		"Let the dough rest under a damp cloth.",
		"Dice the onion, the carrot and the celery.",
		"Toast the spices in a dry pan.",
		"Skim the stock and keep it at a simmer.",
		"Fold the egg whites in with a light hand.",
		"Rest the roast before you carve it.",
		"Deglaze the pan with a splash of stock.",
		"Taste the sauce and season it again.",
		"Proof the yeast in warm milk.",
		"Sharpen the knife before the first cut.",
		"Butter the tin and dust it with flour.",
		"Reduce the sauce by half.",
		"Warm the plates before you serve.",
		"Garnish with chopped parsley.",
	}
}

// NewReply returns the reply of the fake engine to a prompt. The reply
// depends on the prompt only, so the same prompt always gets the same reply
// and a test knows it. The reply never repeats the prompt. A limit above 0
// cuts the reply after that many tokens.
func NewReply(prompt string, limit int) Reply {
	h := fnv.New32a()
	_, _ = h.Write([]byte(prompt))
	seed := int(h.Sum32() >> 8)

	lines := sentences()
	count := 4 + seed%12
	start := seed / 12 % len(lines)
	words := strings.Fields(opening)
	for i := range count {
		// The step has no factor in common with the number of sentences,
		// so no sentence comes twice in one reply.
		words = append(words, strings.Fields(lines[(start+i*5)%len(lines)])...)
	}

	truncated := limit > 0 && len(words) > limit
	if truncated {
		words = words[:limit]
	}
	tokens := make([]string, len(words))
	for i, word := range words {
		if i > 0 {
			word = " " + word
		}
		tokens[i] = word
	}
	return Reply{Tokens: tokens, Truncated: truncated}
}

// ThinkingTokens returns the thinking that the fake engine writes before a
// reply. The text is fixed, and the tokens are cut the way NewReply cuts a
// reply: every token but the first starts with a blank.
func ThinkingTokens() []string {
	words := strings.Fields("Check the steps in order before you write.")
	tokens := make([]string, len(words))
	for i, word := range words {
		if i > 0 {
			word = " " + word
		}
		tokens[i] = word
	}
	return tokens
}

// prompt is what the fake engine keeps of the input of a request: its
// tokens, and the text that selects the reply. It keeps no text of a
// message besides that.
type prompt struct {
	// tokens holds one hash for each token. The hashes are enough to count
	// the tokens and to find how much of the prompt the request before had
	// too.
	tokens []uint64
	// seed is the text of the last user message.
	seed string
	// images is the number of images in the prompt.
	images int
	// think is true when the reply starts with thinking.
	think bool
}

func hashToken(text string) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(text))
	return h.Sum64()
}

// addMessage adds the tokens that a chat template puts around a message.
func (p *prompt) addMessage(role string) {
	p.tokens = append(p.tokens, hashToken("<|message|>"), hashToken(role), hashToken("<|text|>"))
}

// addText adds one token for each word.
func (p *prompt) addText(text string) {
	for word := range strings.FieldsSeq(text) {
		p.tokens = append(p.tokens, hashToken(word))
	}
}

// addImage adds the tokens of one image.
func (p *prompt) addImage(source string) {
	h := hashToken("<|image|>" + source)
	for range imageTokens {
		p.tokens = append(p.tokens, h)
	}
	p.images++
}

// errContent is the error for message content that is neither a text nor a
// list of parts.
var errContent = errors.New("the content of a message must be a text or a list of parts")

// part is one part of the content of a message, in the form of the OpenAI
// API or of the Anthropic API. The fake engine reads the text and the
// source of an image, and counts every other part by its words.
type part struct {
	Type     string `json:"type"`
	Text     string `json:"text"`
	ImageURL struct {
		URL string `json:"url"`
	} `json:"image_url"`
	Source struct {
		Data string `json:"data"`
		URL  string `json:"url"`
	} `json:"source"`
}

// addContent adds the content of one message and returns its text. The
// content is a text or a list of parts.
func (p *prompt) addContent(raw json.RawMessage) (string, error) {
	raw = bytes.TrimSpace(raw)
	switch {
	case len(raw) == 0 || bytes.Equal(raw, []byte("null")):
		return "", nil
	case raw[0] == '"':
		var text string
		if err := json.Unmarshal(raw, &text); err != nil {
			return "", errContent
		}
		p.addText(text)
		return text, nil
	case raw[0] == '[':
		var parts []json.RawMessage
		if err := json.Unmarshal(raw, &parts); err != nil {
			return "", errContent
		}
		var texts []string
		for _, rawPart := range parts {
			var one part
			if err := json.Unmarshal(rawPart, &one); err != nil {
				return "", errContent
			}
			switch one.Type {
			case "text", "input_text":
				p.addText(one.Text)
				texts = append(texts, one.Text)
			case "image_url":
				p.addImage(one.ImageURL.URL)
			case "image":
				p.addImage(one.Source.Data + one.Source.URL)
			default:
				// A tool call, a tool result, a document: the words of the
				// part stand for its tokens.
				p.addText(string(rawPart))
			}
		}
		return strings.Join(texts, " "), nil
	default:
		return "", errContent
	}
}
