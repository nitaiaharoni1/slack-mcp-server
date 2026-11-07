package text

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/slack-go/slack"
)

const documentEM = "\u2003\u2003"

// documentCellText joins a cell's visible text and its mention and link tokens.
func documentCellText(t *testing.T, cell *slack.RichTextBlock) string {
	t.Helper()
	section, ok := cell.Elements[0].(*slack.RichTextSection)
	if !ok || len(cell.Elements) != 1 {
		t.Fatalf("a cell must hold exactly one section, got %#v", cell.Elements)
	}
	var b strings.Builder
	for _, elem := range section.Elements {
		switch e := elem.(type) {
		case *slack.RichTextSectionTextElement:
			b.WriteString(e.Text)
		case *slack.RichTextSectionUserElement:
			b.WriteString("<@" + e.UserID + ">")
		case *slack.RichTextSectionBroadcastElement:
			b.WriteString("<!" + e.Range + ">")
		case *slack.RichTextSectionLinkElement:
			b.WriteString("[" + e.Text + "](" + e.URL + ")")
		default:
			t.Fatalf("unexpected element %#v", elem)
		}
	}
	return b.String()
}

func TestDocumentBlockHebrewLayout(t *testing.T) {
	md := strings.Join([]string{
		"היי <!channel>",
		"סקירה קצרה של הגרסה.",
		"",
		"---",
		"",
		"# 1. שיחות",
		"",
		"## 1.1 חיבור מהיר",
		"",
		"- פריט ראשון",
		"- פריט שני",
		"",
		"## 1.2 ניתוק",
		"- פריט שלישי",
	}, "\n")

	table, err := DocumentBlock(md)
	if err != nil {
		t.Fatal(err)
	}
	if len(table.ColumnSettings) != 1 || table.ColumnSettings[0].Align != slack.ColumnAlignmentRight || !table.ColumnSettings[0].IsWrapped {
		t.Fatalf("column settings = %+v, want one wrapped column aligned right", table.ColumnSettings)
	}
	if len(table.Rows) != 3 {
		t.Fatalf("rows = %d, want the greeting, the overview and the section", len(table.Rows))
	}

	if got, want := documentCellText(t, table.Rows[0][0]), rlm+"היי "+lrm+"<!channel>"+rlm; got != want {
		t.Errorf("greeting row\n  got:  %q\n  want: %q", got, want)
	}
	if got, want := documentCellText(t, table.Rows[1][0]), rlm+"\n"+rlm+"סקירה קצרה של הגרסה."+rlm+"\n"+rlm; got != want {
		t.Errorf("overview row\n  got:  %q\n  want: %q", got, want)
	}
	want := strings.Join([]string{
		rlm,
		rlm + "1. שיחות" + rlm,
		rlm,
		rlm + documentEM + rlm + "1.1 חיבור מהיר" + rlm,
		rlm + documentEM + documentEM + rlm + "• פריט ראשון" + rlm,
		rlm + documentEM + documentEM + rlm + "• פריט שני" + rlm,
		rlm,
		rlm + documentEM + rlm + "1.2 ניתוק" + rlm,
		rlm + documentEM + documentEM + rlm + "• פריט שלישי" + rlm,
		rlm,
	}, "\n")
	if got := documentCellText(t, table.Rows[2][0]); got != want {
		t.Errorf("section row\n  got:  %q\n  want: %q", got, want)
	}
}

func TestDocumentBlockHeadingIsBoldItsItemsAreNot(t *testing.T) {
	table, err := DocumentBlock("Hello\n\nmore\n---\n# Title\n- item")
	if err != nil {
		t.Fatal(err)
	}
	section := table.Rows[2][0].Elements[0].(*slack.RichTextSection)
	for _, elem := range section.Elements {
		e, ok := elem.(*slack.RichTextSectionTextElement)
		if !ok {
			t.Fatalf("unexpected element %#v", elem)
		}
		bold := e.Style != nil && e.Style.Bold
		if strings.Contains(e.Text, "Title") != bold {
			t.Errorf("%q: bold = %v", e.Text, bold)
		}
	}
}

func TestDocumentBlockEnglishAlignsLeftAndNests(t *testing.T) {
	table, err := DocumentBlock("Hi team\n---\n- one\n  - two\n    - three\n1. numbered\nplain paragraph")
	if err != nil {
		t.Fatal(err)
	}
	if got := table.ColumnSettings[0].Align; got != slack.ColumnAlignmentLeft {
		t.Errorf("align = %q, want left", got)
	}
	want := strings.Join([]string{
		lrm,
		lrm + documentEM + "• one",
		lrm + documentEM + documentEM + "◦ two",
		lrm + documentEM + documentEM + documentEM + "▪ three",
		lrm + documentEM + "1. numbered",
		"plain paragraph",
		lrm,
	}, "\n")
	if got := documentCellText(t, table.Rows[1][0]); got != want {
		t.Errorf("row\n  got:  %q\n  want: %q", got, want)
	}
}

func TestDocumentBlockInlineElements(t *testing.T) {
	table, err := DocumentBlock("Title\n---\nsee **[docs](https://a.io/x)** and `co*de*` for <@U123> ~~old~~ *new* https://b.io/y__z__w.")
	if err != nil {
		t.Fatal(err)
	}
	section := table.Rows[1][0].Elements[0].(*slack.RichTextSection)
	seen := map[string]bool{}
	for _, elem := range section.Elements {
		switch e := elem.(type) {
		case *slack.RichTextSectionLinkElement:
			switch e.URL {
			case "https://a.io/x":
				seen["bold link"] = e.Text == "docs" && e.Style != nil && e.Style.Bold
			case "https://b.io/y__z__w":
				seen["bare link"] = true
			}
		case *slack.RichTextSectionUserElement:
			seen["mention"] = e.UserID == "U123"
		case *slack.RichTextSectionTextElement:
			switch {
			case e.Style != nil && e.Style.Code:
				seen["code"] = e.Text == "co*de*"
			case e.Style != nil && e.Style.Strike:
				seen["strike"] = e.Text == "old"
			case e.Style != nil && e.Style.Italic:
				seen["italic"] = e.Text == "new"
			}
			if strings.Contains(e.Text, "**") || strings.Contains(e.Text, "~~") {
				t.Errorf("markdown delimiter left in %q", e.Text)
			}
		}
	}
	for _, name := range []string{"bold link", "bare link", "mention", "code", "strike", "italic"} {
		if !seen[name] {
			t.Errorf("missing %s in %#v", name, section.Elements)
		}
	}
}

func TestDocumentBlockRefusals(t *testing.T) {
	long := strings.Repeat("word ", MaxDocumentChars/5+1)
	var manyRows []string
	for i := 0; i <= MaxDocumentRows; i++ {
		manyRows = append(manyRows, fmt.Sprintf("row %d", i), "---")
	}
	for name, md := range map[string]string{
		"empty":    " \n\t\n",
		"dividers": "---\n---",
		"fence":    "Title\n```\ncode\n```",
		"quote":    "Title\n> quoted",
		"table":    "Title\n| a | b |\n| --- | --- |\n| 1 | 2 |",
		"too long": long,
		"too many": strings.Join(manyRows, "\n"),
	} {
		if _, err := DocumentBlock(md); err == nil {
			t.Errorf("%s: DocumentBlock accepted it", name)
		}
	}
}

// A row at the limit passes: the refusal is for what Slack would refuse.
func TestDocumentBlockAtTheRowLimit(t *testing.T) {
	var rows []string
	for i := 0; i < MaxDocumentRows; i++ {
		rows = append(rows, fmt.Sprintf("row %d", i), "---")
	}
	table, err := DocumentBlock(strings.Join(rows, "\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(table.Rows) != MaxDocumentRows {
		t.Errorf("rows = %d, want %d", len(table.Rows), MaxDocumentRows)
	}
}

// The block must survive Slack's JSON shape and read back as the document.
func TestDocumentBlockRoundTrip(t *testing.T) {
	table, err := DocumentBlock("היי <@U1>\nסקירה\n---\n# כותרת\n## תת כותרת\n- פריט")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal([]slack.Block{table})
	if err != nil {
		t.Fatal(err)
	}
	var blocks slack.Blocks
	if err := json.Unmarshal(raw, &blocks); err != nil {
		t.Fatal(err)
	}
	got := ProcessText(BlocksToText(blocks))
	for _, keep := range []string{"היי <@U1>", "\n---\n", "כותרת", "\n  *תת כותרת*\n", "\n    • פריט"} {
		if !strings.Contains(got, keep) {
			t.Errorf("lost %q:\n%s", keep, got)
		}
	}
}
