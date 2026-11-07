package handler

import (
	"errors"
	"strings"
	"testing"

	"github.com/slack-go/slack"
	"go.uber.org/zap"
)

func TestCheckLayout(t *testing.T) {
	blocks := []slack.Block{slack.NewDividerBlock()}
	cases := []struct {
		name, layout, contentType string
		blocks                    []slack.Block
		wantErr                   bool
	}{
		{"unset", "", "text/plain", blocks, false},
		{"document", "document", "text/markdown", nil, false},
		{"unknown", "wide", "text/markdown", nil, true},
		{"with blocks", "document", "text/markdown", blocks, true},
		{"with plain text", "document", "text/plain", nil, true},
	}
	for _, c := range cases {
		if err := checkLayout(c.layout, c.contentType, c.blocks); (err != nil) != c.wantErr {
			t.Errorf("%s: err = %v, wantErr %v", c.name, err, c.wantErr)
		}
	}
}

func TestDocumentLayoutSendsATableWithFallbackText(t *testing.T) {
	ch := &ConversationsHandler{logger: zap.NewNop()}
	options, err := ch.messageContentOptions(&addMessageParams{
		text:        "# כותרת\n\n**מודגש** ועוד",
		contentType: "text/markdown",
		layout:      layoutDocument,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, values, err := slack.UnsafeApplyMsgOptions("token", "C1", "", options...)
	if err != nil {
		t.Fatal(err)
	}
	if got := values.Get("blocks"); !strings.Contains(got, `"type":"table"`) || !strings.Contains(got, `"align":"right"`) {
		t.Errorf("blocks = %s, want a right-aligned table", got)
	}
	if got := values.Get("text"); !strings.Contains(got, "מודגש ועוד") || strings.Contains(got, "**") {
		t.Errorf("fallback text = %q, want it without markdown", got)
	}
}

func TestWithSlackDetails(t *testing.T) {
	plain := errors.New("boom")
	if got := withSlackDetails(plain); got != plain {
		t.Errorf("a plain error changed: %v", got)
	}
	coded := slack.SlackErrorResponse{Err: "invalid_blocks"}
	if got := withSlackDetails(coded).Error(); got != "invalid_blocks" {
		t.Errorf("a code with no details = %q", got)
	}
	coded.ResponseMetadata.Messages = []string{"[ERROR] no more than 100 rows"}
	if got := withSlackDetails(coded).Error(); got != "invalid_blocks: [ERROR] no more than 100 rows" {
		t.Errorf("details = %q", got)
	}
}
