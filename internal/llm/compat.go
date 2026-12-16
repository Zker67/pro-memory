// Provider compatibility heuristics for OpenAI-compatible / Anthropic gateways.
//
// Regular expressions ported from lonelyman0108/kioku @ 4634f1a4607486d86089f41a53b243180bee4d25 (Apache-2.0):
// apps/server/src/models/compatibilityCache.ts (TEMPERATURE_UNSUPPORTED_RE, REASONING_EXPLICIT_RE,
// GENERIC_PARAM_UNSUPPORTED_RE, OTHER_PARAM_NAMED_RE, QUOTA_ERROR_RE, CONTEXT_LENGTH_RE,
// isReasoningUnsupportedError, extractErrorMessageText). See NOTICE at the repository root.
package llm

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

var (
	temperatureUnsupportedRE  = regexp.MustCompile(`(?i)\btemperature\b`)
	reasoningExplicitRE       = regexp.MustCompile(`(?i)reasoning[_ -]?effort|\bthinking\b|does not support .*reasoning`)
	genericParamUnsupportedRE = regexp.MustCompile(`(?i)unknown (?:field|parameter)|unrecognized request argument|unsupported (?:parameter|value|field)|extra inputs are not permitted`)
	otherParamNamedRE         = regexp.MustCompile(`(?i)\b(?:max_tokens|max_completion_tokens|response_format|messages|tools|tool_choice|top_p|presence_penalty|frequency_penalty|seed|stop|stream_options|include_usage)\b`)
	responseFormatRE          = regexp.MustCompile(`(?i)\bresponse_format\b|\bjson_object\b|json[ _-]mode`)
	quotaErrorRE              = regexp.MustCompile(`(?i)insufficient_quota|exceeded your current quota|quota exceeded|billing|credit balance|余额不足|额度(?:不足|已用尽|耗尽)`)
	contextLengthRE           = regexp.MustCompile(`(?i)context_length_exceeded|maximum context length|too many tokens|prompt is too long|input.*too long|上下文.*超`)
)

func isReasoningUnsupportedError(detail string) bool {
	if reasoningExplicitRE.MatchString(detail) {
		return true
	}
	return genericParamUnsupportedRE.MatchString(detail) && !otherParamNamedRE.MatchString(detail)
}

// extractErrorMessageText prefers the human-readable message inside a JSON error body.
func extractErrorMessageText(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if !strings.HasPrefix(trimmed, "{") {
		return raw
	}
	var parsed map[string]any
	if json.Unmarshal([]byte(trimmed), &parsed) != nil {
		return raw
	}
	switch v := parsed["error"].(type) {
	case string:
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	case map[string]any:
		if msg, ok := v["message"].(string); ok && strings.TrimSpace(msg) != "" {
			return strings.TrimSpace(msg)
		}
	}
	for _, key := range []string{"message", "detail"} {
		if msg, ok := parsed[key].(string); ok && strings.TrimSpace(msg) != "" {
			return strings.TrimSpace(msg)
		}
	}
	return raw
}

// TruncatedError reports that the model stopped at its output token limit before finishing the JSON.
type TruncatedError struct {
	Provider string
}

func (e *TruncatedError) Error() string {
	return fmt.Sprintf("%s output truncated at max tokens before a complete JSON object", e.Provider)
}

// IsTruncated reports whether err is an output-length truncation.
func IsTruncated(err error) bool {
	var te *TruncatedError
	return errors.As(err, &te)
}

// IsQuotaError reports billing/quota exhaustion, which no retry of the same batch can fix.
func IsQuotaError(err error) bool {
	var resp *responseError
	return errors.As(err, &resp) && quotaErrorRE.MatchString(resp.message)
}

// IsContextLengthError reports that the submitted batch exceeded the model's context window.
func IsContextLengthError(err error) bool {
	var resp *responseError
	return errors.As(err, &resp) && contextLengthRE.MatchString(resp.message)
}

// paramDowngrade picks at most one request parameter to drop after an HTTP 400 that names it as
// unsupported. Content-policy rejections never trigger a downgrade.
func paramDowngrade(err error, payload map[string]any) string {
	var resp *responseError
	if !errors.As(err, &resp) || resp.status != 400 || resp.policy {
		return ""
	}
	detail := extractErrorMessageText(resp.message)
	if contextLengthRE.MatchString(detail) || quotaErrorRE.MatchString(detail) {
		return ""
	}
	if _, sent := payload["response_format"]; sent && responseFormatRE.MatchString(detail) {
		return "response_format"
	}
	if _, sent := payload["temperature"]; sent && temperatureUnsupportedRE.MatchString(detail) {
		return "temperature"
	}
	if _, sent := payload["thinking"]; sent && isReasoningUnsupportedError(detail) {
		return "thinking"
	}
	return ""
}
