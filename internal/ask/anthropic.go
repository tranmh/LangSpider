package ask

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

const (
	apiID           = "anthropic-api"
	defaultAPIModel = "claude-sonnet-5-6"
	// Thinking counts as well.
	maxAPITokens = 16000
)

// anthropicAPI calls the API with a key.
type anthropicAPI struct {
	key     string
	model   string
	timeout time.Duration
	client  anthropic.Client
}

// NewAnthropicAPI returns the provider for the Anthropic API. Without a key it is
// not available.
func NewAnthropicAPI(key, model string, timeout time.Duration, options ...option.RequestOption) Provider {
	if model == "" {
		model = defaultAPIModel
	}
	// The key is the only credential: the SDK would also look for tokens and profiles.
	options = append([]option.RequestOption{option.WithoutEnvironmentDefaults(), option.WithAPIKey(key)}, options...)
	return &anthropicAPI{key, model, timeout, anthropic.NewClient(options...)}
}

func (a *anthropicAPI) ID() string    { return apiID }
func (a *anthropicAPI) Label() string { return "Anthropic API" }
func (a *anthropicAPI) Model() string { return a.model }

func (a *anthropicAPI) Available() *Error {
	if a.key == "" {
		return errorf(CodeUnavailable, "Set it in the environment of the LangSpider server and restart it.", "ANTHROPIC_API_KEY is not set.")
	}
	return nil
}

func (a *anthropicAPI) Generate(ctx context.Context, system string, messages []Message) (*Reply, error) {
	if err := a.Available(); err != nil {
		return nil, err
	}
	params := anthropic.MessageNewParams{
		Model:     a.model,
		MaxTokens: maxAPITokens,
		// The same for all questions, unlike the messages.
		System: []anthropic.TextBlockParam{{Text: system, CacheControl: anthropic.NewCacheControlEphemeralParam()}},
	}
	for _, m := range messages {
		message := anthropic.NewUserMessage
		if m.Assistant {
			message = anthropic.NewAssistantMessage
		}
		params.Messages = append(params.Messages, message(anthropic.NewTextBlock(m.Text)))
	}
	// Some models before the fifth generation do not take this.
	if !strings.Contains(a.model, "-4-") {
		params.OutputConfig = anthropic.OutputConfigParam{Effort: anthropic.OutputConfigEffortMedium}
	}
	run, cancel := context.WithTimeout(ctx, a.timeout) // for all tries of the SDK
	defer cancel()
	message, err := a.client.Messages.New(run, params)
	switch {
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case run.Err() != nil:
		return nil, errorf(CodeTimeout, "Try again, or set LANGSPIDER_ASK_TIMEOUT to more.", "The Anthropic API did not answer within %v.", a.timeout)
	case err != nil:
		return nil, apiError(err)
	}
	switch message.StopReason {
	case anthropic.StopReasonRefusal:
		return nil, errorf(CodeDeclined, "Put the question in other words.", "The model declined to answer this question.")
	case anthropic.StopReasonMaxTokens:
		return nil, errorf(CodeProvider, "Ask for less at once.", "The answer of the model was too long.")
	}
	reply := &Reply{Model: message.Model, Usage: Usage{
		InputTokens:  message.Usage.InputTokens + message.Usage.CacheCreationInputTokens + message.Usage.CacheReadInputTokens,
		OutputTokens: message.Usage.OutputTokens,
	}}
	for _, block := range message.Content {
		if text, ok := block.AsAny().(anthropic.TextBlock); ok {
			reply.Text += text.Text
		}
	}
	if strings.TrimSpace(reply.Text) == "" {
		return nil, errorf(CodeProvider, "Try again.", "The model gave an empty answer.")
	}
	return reply, nil
}

// apiError puts a failure in words. The error of the SDK holds the request, so it
// is not passed on.
func apiError(err error) *Error {
	var e *anthropic.Error
	if !errors.As(err, &e) {
		return errorf(CodeProvider, "Check the network connection of the LangSpider server.", "The Anthropic API is not reachable.")
	}
	switch e.StatusCode {
	case http.StatusUnauthorized:
		return errorf(CodeLogin, "Check ANTHROPIC_API_KEY in the environment of the LangSpider server.", "The Anthropic API does not accept the key.")
	case http.StatusPaymentRequired:
		return errorf(CodeLimit, "Check the billing of the organization that the key belongs to.", "The Anthropic API reports a billing problem.")
	case http.StatusForbidden:
		return errorf(CodeLogin, "Check the permissions of the key in the Claude Console.", "The API key may not do this.")
	case http.StatusNotFound:
		return errorf(CodeModel, "Check LANGSPIDER_ASK_MODEL.", "The Anthropic API does not know the model, or the key has no access to it.")
	case http.StatusTooManyRequests:
		return errorf(CodeLimit, "Wait a moment and try again.", "The rate or spending limit of the Anthropic API is reached.")
	}
	if e.StatusCode >= 500 {
		return errorf(CodeProvider, "Try again in a moment.", "The Anthropic API is overloaded or has a problem (HTTP %d).", e.StatusCode)
	}
	return errorf(CodeProvider, "Check LANGSPIDER_ASK_MODEL.", "The Anthropic API refused the request (HTTP %d): %s", e.StatusCode, clip(e.Message, 300))
}
