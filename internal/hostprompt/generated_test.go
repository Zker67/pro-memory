package hostprompt

import "testing"

func TestAuthorshipDeclaration(t *testing.T) {
	const header = "This is an app-generated request for a suggested next user message. The user did not write this message."
	for _, text := range []string{header, " \ufeff\n" + header + "\n\nDifferent wording", "THIS IS AN APP-GENERATED REQUEST for a composer draft.\r\n The user did not write this message.\n"} {
		if !AppGenerated(text) {
			t.Errorf("missed generated header: %q", text)
		}
	}
	for _, text := range []string{"", "预测用户下一条消息，返回 JSON", "Predict the single message this user is most likely to type next.", "This is an app-generated request for a suggested next user message.", "The user did not write this message.", "> " + header, "请解释这段内容\n" + header, "`" + header + "`", "This is an app-generated request example. Please review it. The user did not write this message."} {
		if AppGenerated(text) {
			t.Errorf("suppressed real input: %q", text)
		}
	}
}
