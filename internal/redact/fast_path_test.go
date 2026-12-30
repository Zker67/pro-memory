package redact

import (
	"strings"
	"testing"
	"unicode"
)

func sanitizeWithoutGate(text string) string {
	return replaceAllSecrets(StripInjected(text))
}

func replaceAllSecrets(out string) string {
	for i, re := range secretPatterns {
		if i == len(secretPatterns)-1 {
			out = re.ReplaceAllString(out, `${1}[REDACTED]${3}`)
		} else {
			out = re.ReplaceAllString(out, "[REDACTED]")
		}
	}
	return out
}

// Guard the fixed byte widths if Go ever changes its Unicode folding tables.
func TestASCIISecretFolds(t *testing.T) {
	for letter := 'a'; letter <= 'z'; letter++ {
		for r := unicode.SimpleFold(letter); r != letter; r = unicode.SimpleFold(r) {
			if r > unicode.MaxASCII && !possibleSecret(string(r)) {
				t.Fatalf("unhandled ASCII fold %U", r)
			}
		}
	}
}

func TestSanitizeFastPathMatchesEveryRule(t *testing.T) {
	for _, s := range []string{"hello", "中文上下文", "Bearer abc==", "abc PASSWORD:XYZxyz1234", "sk-" + strings.Repeat("x", 20), "github_pat_" + strings.Repeat("a", 24), "AKIA1234567890123456", "AIza" + strings.Repeat("a", 30), "-----BEGIN RSA PRIVATE KEY-----\nexample\n-----END RSA PRIVATE KEY-----", InjectOpenTag + "old" + InjectCloseTag + "api_key=123456789", "ſK-" + strings.Repeat("k", 20)} {
		if got, want := Sanitize(s), sanitizeWithoutGate(s); got != want {
			t.Fatal("combined gate changed redaction")
		}
	}
}

func checkRedaction(t *testing.T, text string) {
	t.Helper()
	plain := StripInjected(text)
	if anySecret.MatchString(plain) && !possibleSecret(plain) {
		t.Fatal("literal filter missed a regular expression match")
	}
	if Sanitize(text) != sanitizeWithoutGate(text) {
		t.Fatal("literal filter changed redaction")
	}
}

func TestSecretPrefixFolds(t *testing.T) {
	// Exhaust every combination in the same simple-fold equivalence classes
	// used by regexp, including multiple non-ASCII letters in one prefix.
	for _, prefix := range []string{"sk-", "ghp_", "github_pat_", "AIza", "AKIA", "Bearer", "apikey", "api_key", "api-key", "secret", "token", "password", "passwd"} {
		value := strings.Repeat("a", 25)
		switch prefix {
		case "AKIA":
			value = strings.Repeat("0", 16)
		case "Bearer":
			value = "\f" + value
		case "sk-", "ghp_", "github_pat_", "AIza":
		default:
			value = "\t\r\n\f : '" + value + "'"
		}
		var visit func(string, string)
		visit = func(done, rest string) {
			if rest == "" {
				text := done + value
				// A leading long s is not an ASCII word character. Precede
				// it with one so the sk- pattern's boundary still matches.
				if strings.HasPrefix(text, "ſ") {
					text = "x" + text
				}
				if !anySecret.MatchString(text) {
					t.Fatalf("bad fixture for prefix %q", done)
				}
				checkRedaction(t, text)
				return
			}
			first := rune(rest[0])
			for r := first; ; {
				visit(done+string(r), rest[1:])
				r = unicode.SimpleFold(r)
				if r == first {
					break
				}
			}
		}
		visit("", prefix)
	}
}

func FuzzSecretFilter(f *testing.F) {
	block := InjectOpenTag + "hidden\nsecret=12345678" + InjectCloseTag
	for _, text := range []string{
		"ordinary text: passwords, tasks and api keys", "password\v=12345678", "xſK-0123456789012345",
		"  to" + block + "ken=12345678 ", "Bearer sk-abcdefghijklmnop token='12345678'",
		"-----BEGIN PRIVATE KEY-----\nbody\n-----END PRIVATE KEY-----",
		"-----BEGIN RSA PRIVATE KEY-----\nsecret=12345678\n-----END RSA PRIVATE KEY-----",
		"\xffAPI-KEY=12345678\xfe", "pass" + block + "wd=abcdefgh", "Bearer\t0123===\n" + block,
	} {
		f.Add(text)
	}
	f.Fuzz(func(t *testing.T, text string) { checkRedaction(t, text) })
}

func BenchmarkTranscriptRedaction(b *testing.B) {
	text := strings.Repeat("Review code for synthetic ticket 2-1198 and write a new unit test. ", 8)
	for _, c := range []struct {
		name string
		fn   func(string) string
	}{{"sequential", sanitizeWithoutGate}, {"combined", sanitizeCombined}, {"filtered", Sanitize}} {
		b.Run(c.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				c.fn(text)
			}
		})
	}
}

func sanitizeCombined(text string) string {
	out := StripInjected(text)
	if !anySecret.MatchString(out) {
		return out
	}
	return replaceAllSecrets(out)
}

func BenchmarkLongMemory(b *testing.B) {
	for name, line := range map[string]string{
		"clean":      "Review the project and write a regression test. 记录本次讨论的主要决策和后续任务。\n",
		"structured": "{\"id\":12,\"title\":\"version_1\",\"url\":\"https://example.org/a?b=c\"}\n",
		"match":      "记录发布流程。Bearer demo==\n",
	} {
		text := strings.Repeat(line, 65536/len(line))
		for _, c := range []struct {
			name string
			fn   func(string) string
		}{{"combined", sanitizeCombined}, {"filtered", Sanitize}} {
			b.Run(name+"/"+c.name, func(b *testing.B) {
				b.ReportAllocs()
				b.SetBytes(int64(len(text)))
				for b.Loop() {
					c.fn(text)
				}
			})
		}
	}
}
