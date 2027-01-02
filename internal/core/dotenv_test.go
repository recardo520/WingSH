package core

import "testing"

func TestDotenvPreservesFormattingAndRejectsEvaluation(t *testing.T) {
	original := []byte("  export DB = \"old value\"  # keep\r\nPORT='8080'\r\nPLAIN=ok # unchanged\r\n")
	value := []byte("literal $VALUE # with 'quote'")
	result, err := setSecretFields(original, map[string][]byte{"DB": value})
	want := "  export DB = \"literal \\$VALUE # with 'quote'\"  # keep\r\nPORT='8080'\r\nPLAIN=ok # unchanged\r\n"
	if err != nil || string(result) != want || string(value) != "literal $VALUE # with 'quote'" {
		t.Fatalf("%q %v", result, err)
	}
	for _, input := range []string{"A=\"$HOME\"", "A=${X}", "A=$(id)", "A=`id`", "A=one\nexport A=two", "A=\"missing", "A=\"one\" trailing", "A=\"bad\\q\""} {
		if _, err := setSecretFields([]byte(input), map[string][]byte{"A": []byte("value")}); err == nil {
			t.Fatalf("accepted %q", input)
		}
	}
	for _, input := range []string{"A='literal $HOME'", `A="escaped\n\t\"quote\""`, "A = one two  # comment"} {
		if _, err := setSecretFields([]byte(input), map[string][]byte{"A": []byte("value")}); err != nil {
			t.Fatalf("rejected %q %v", input, err)
		}
	}
}
