package cortexrecall

import "testing"

func TestFrontMatterWithWindowsLineEndings(t *testing.T) {
	fm, body := ParseFrontMatter([]byte("---\r\nname: Deploy rule\r\ndescription: How to deploy\r\ntype: feedback\r\n---\r\nAsk first.\r\nThen deploy.\r\n"))
	if fm != (FrontMatter{Name: "Deploy rule", Description: "How to deploy", Type: "feedback"}) {
		t.Errorf("front matter = %+v", fm)
	}
	if body != "\nAsk first.\nThen deploy.\n" {
		t.Errorf("body = %q", body)
	}
}
