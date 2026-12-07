package openaichat

import (
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"
)

const MaxHistoryPairs = 8
const MaxConversationBytes = MaxPromptBytes

// HistoryPair supplies a saved user/assistant pair. The adapter builds the
// role names; neither the host nor text can insert system or tool messages.
type HistoryPair struct {
	UserText, AssistantText string
}

type ConversationConfig struct {
	Endpoint, Model, Prompt, Token string
	MaxCompletionTokens            int
	History                        []HistoryPair
}

// ValidateConversationSelection is deliberately stricter than the standalone
// prompt command: the saved-session confirmation shows an exact ASCII URL
// and an unambiguous visible model identifier.
func ValidateConversationSelection(endpoint, model string, outputLimit int) error {
	if err := ValidateSelection(endpoint, model, outputLimit); err != nil {
		return err
	}
	if strings.ContainsFunc(endpoint, func(r rune) bool { return r <= 32 || r >= 127 }) ||
		strings.ContainsFunc(model, func(r rune) bool { return unicode.Is(unicode.Cf, r) }) {
		return ErrConfig
	}
	return nil
}

// ValidConversationText checks exactly the text shown and sent. CR, LF and
// tabs are preserved; invisible formatting/control characters are refused.
func ValidConversationText(text string) bool {
	return len(text) > 0 && len(text) <= MaxConversationBytes &&
		strings.TrimSpace(text) != "" && SafeConversationFragment(text)
}

// SafeConversationFragment accepts whitespace-only streaming deltas while
// refusing the same unsafe controls as a complete text before display.
func SafeConversationFragment(text string) bool {
	return utf8.ValidString(text) && !strings.ContainsFunc(text, func(r rune) bool {
		return (unicode.IsControl(r) && r != '\t' && r != '\n' && r != '\r') || unicode.Is(unicode.Cf, r)
	})
}

func NewConversation(c ConversationConfig) (*Adapter, error) {
	return newConversationWithTransport(c, defaultTransport())
}

func newConversationWithTransport(c ConversationConfig, transport http.RoundTripper) (*Adapter, error) {
	if err := ValidateConversationSelection(c.Endpoint, c.Model, c.MaxCompletionTokens); err != nil {
		return nil, err
	}
	if !ValidConversationText(c.Prompt) || len(c.History) > MaxHistoryPairs {
		return nil, ErrConfig
	}
	left := MaxConversationBytes - len(c.Prompt)
	messages := make([]message, 0, 2*len(c.History)+1)
	for _, pair := range c.History {
		if !ValidConversationText(pair.UserText) || !ValidConversationText(pair.AssistantText) ||
			len(pair.UserText) > left || len(pair.AssistantText) > left-len(pair.UserText) {
			return nil, ErrConfig
		}
		left -= len(pair.UserText) + len(pair.AssistantText)
		messages = append(messages, message{"user", pair.UserText}, message{"assistant", pair.AssistantText})
	}
	messages = append(messages, message{"user", c.Prompt})
	return newWithMessages(Config{
		Endpoint: c.Endpoint, Model: c.Model, Token: c.Token, MaxCompletionTokens: c.MaxCompletionTokens,
	}, messages, transport)
}
