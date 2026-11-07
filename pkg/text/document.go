package text

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/slack-go/slack"
)

// Slack's limits for a table block.
const (
	MaxDocumentChars = 10000
	MaxDocumentRows  = 100
)

// documentIndent is one level of nesting. Slack refuses a list inside a table
// cell, so a level is written as wide spaces, which it keeps at a line's start.
const documentIndent = "  "

var documentBullets = []string{"•", "◦", "▪"}

// plainTokenRe matches what plain text still turns into elements: mentions,
// channel and broadcast references, Slack links and bare URLs.
var plainTokenRe = regexp.MustCompile(`<([@#!])([^>|]+)(?:\|([^>]*))?>|<((?:https?|mailto):[^>|]+)(?:\|([^>]*))?>|https?://[^\s<>\x{200e}\x{200f}]*[^\s<>\x{200e}\x{200f}.,;:!?)\]'"]`)

// PlainElements turns s into rich text elements that show it as written, with
// its mentions and links working.
func PlainElements(s string, style *slack.RichTextSectionTextStyle) []slack.RichTextSectionElement {
	var elems []slack.RichTextSectionElement
	last := 0
	for _, m := range plainTokenRe.FindAllStringSubmatchIndex(s, -1) {
		if m[0] > last {
			elems = append(elems, slack.NewRichTextSectionTextElement(s[last:m[0]], style))
		}
		group := func(i int) string {
			if m[2*i] < 0 {
				return ""
			}
			return s[m[2*i]:m[2*i+1]]
		}
		switch id := group(2); {
		case group(1) == "@":
			elems = append(elems, slack.NewRichTextSectionUserElement(id, style))
		case group(1) == "#":
			elems = append(elems, slack.NewRichTextSectionChannelElement(id, style))
		case group(1) == "!" && (id == "here" || id == "channel" || id == "everyone"):
			elems = append(elems, slack.NewRichTextSectionBroadcastElement(id))
		case group(1) == "!" && strings.HasPrefix(id, "subteam^"):
			elems = append(elems, slack.NewRichTextSectionUserGroupElement(strings.TrimPrefix(id, "subteam^")))
		case group(1) == "!": // a date or another special: its fallback text
			label := group(3)
			if label == "" {
				label = s[m[0]:m[1]]
			}
			elems = append(elems, slack.NewRichTextSectionTextElement(label, style))
		case group(4) != "":
			elems = append(elems, slack.NewRichTextSectionLinkElement(group(4), group(5), style))
		default:
			elems = append(elems, slack.NewRichTextSectionLinkElement(s[m[0]:m[1]], "", style))
		}
		last = m[1]
	}
	if last < len(s) {
		elems = append(elems, slack.NewRichTextSectionTextElement(s[last:], style))
	}
	return elems
}

// documentLine is one line of a table cell. An empty text is a blank line.
type documentLine struct {
	text  string
	level int
	style slack.RichTextSectionTextStyle
}

// DocumentBlock lays out a long markdown message as a one-column table block.
// A table column is the only thing a sender can align in Slack, so this is what
// makes Hebrew and other right-to-left text sit on the right. Each --- starts a
// new row. Headings are bold, what follows a heading is indented below it, and
// lists nest. Slack bolds a table's first row, so the first line gets that row
// to itself. Rows after it get a blank line above and below their text.
func DocumentBlock(md string) (*slack.TableBlock, error) {
	lines := strings.Split(strings.ReplaceAll(md, "\r\n", "\n"), "\n")
	rows, err := documentRows(lines)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, errors.New("text is required")
	}
	if first := rows[0]; len(first) > 1 {
		rest := first[1:]
		if rest[0].text == "" {
			rest = rest[1:]
		}
		rows = append([][]documentLine{first[:1], rest}, rows[1:]...)
	}
	if len(rows) > MaxDocumentRows {
		return nil, fmt.Errorf("the document has %d rows and Slack allows %d: split it into several messages", len(rows), MaxDocumentRows)
	}

	base, align := dirLTR, slack.ColumnAlignmentLeft
	if lineDir(strings.Join(lines, " ")) == dirRTL {
		base, align = dirRTL, slack.ColumnAlignmentRight
	}
	table := slack.NewTableBlock("").WithColumnSettings(slack.ColumnSetting{Align: align, IsWrapped: true})
	chars := 0
	for i, row := range rows {
		elems := documentCell(row, i > 0, base)
		chars += elementChars(elems)
		table.AddRow(slack.NewRichTextBlock("", slack.NewRichTextSection(elems...)))
	}
	if chars > MaxDocumentChars {
		return nil, fmt.Errorf("the document is %d characters with its direction marks and spacing and Slack allows %d: split it into several messages", chars, MaxDocumentChars)
	}
	return table, nil
}

// documentRows splits markdown lines into table rows of indented lines.
func documentRows(lines []string) ([][]documentLine, error) {
	var (
		rows    [][]documentLine
		row     []documentLine
		heading int   // level of the row's last heading
		widths  []int // indentation of the open list levels
		blank   bool  // a blank line is due before the next line
	)
	add := func(line documentLine) {
		if blank && len(row) > 0 {
			row = append(row, documentLine{})
		}
		blank = false
		row = append(row, line)
	}
	flush := func() {
		if len(row) > 0 {
			rows = append(rows, row)
		}
		row, heading, widths, blank = nil, 0, nil, false
	}
	for i, line := range lines {
		bare := stripMarks(line)
		switch {
		case isFence(bare), isTableStart(lines, i), quoteRe.MatchString(bare):
			return nil, errors.New("layout 'document' does not support code blocks, tables or quotes: send them in a separate message")
		case strings.TrimSpace(bare) == "":
			// A heading stays on what it titles: only headings are bold here.
			blank = blank || len(row) > 0 && !row[len(row)-1].style.Bold
		case isHR(bare):
			flush()
		case headingRe.MatchString(bare):
			m := headingRe.FindStringSubmatch(bare)
			heading, widths, blank = len(m[1]), nil, true
			add(documentLine{text: trimMarks(strings.TrimSpace(m[2])), level: heading - 1, style: slack.RichTextSectionTextStyle{Bold: true}})
		case isListItem(bare):
			m := itemRe.FindStringSubmatch(bare)
			width := len(strings.ReplaceAll(m[1], "\t", "    "))
			for len(widths) > 0 && widths[len(widths)-1] > width {
				widths = widths[:len(widths)-1]
			}
			if len(widths) == 0 || widths[len(widths)-1] < width {
				widths = append(widths, width)
			}
			depth := len(widths) - 1
			label := m[2]
			if !isOrderedMarker(m[2]) {
				label = documentBullets[min(depth, len(documentBullets)-1)]
			}
			add(documentLine{text: label + " " + m[4] + trimMarks(m[5]), level: max(heading, 1) + depth})
		default:
			widths = nil
			add(documentLine{text: trimMarks(strings.TrimSpace(bare)), level: heading})
		}
	}
	flush()
	return rows, nil
}

// documentCell renders a row's lines. A blank line holds a direction mark,
// because Slack trims empty lines at the edges of a cell.
func documentCell(row []documentLine, pad bool, base direction) []slack.RichTextSectionElement {
	mark := lrm
	if base == dirRTL {
		mark = rlm
	}
	plain := func(s string) slack.RichTextSectionElement {
		return slack.NewRichTextSectionTextElement(s, nil)
	}
	var elems []slack.RichTextSectionElement
	if pad {
		elems = append(elems, plain(mark+"\n"))
	}
	for i, line := range row {
		if line.text == "" {
			elems = append(elems, plain(mark+"\n"))
			continue
		}
		dir := lineDir(line.text)
		if line.level > 0 {
			lead := lrm
			if dir == dirRTL || dir == dirNone && base == dirRTL {
				lead = rlm
			}
			elems = append(elems, plain(lead+strings.Repeat(documentIndent, line.level)))
		}
		elems = append(elems, inlineElements(markLine(line.text, dir, base), line.style)...)
		if pad || i < len(row)-1 {
			elems = append(elems, plain("\n"))
		}
	}
	if pad {
		elems = append(elems, plain(mark))
	}
	return elems
}

// inlineElements turns one line's markdown styles, links and mentions into
// rich text elements, with style applied to all of them.
func inlineElements(s string, style slack.RichTextSectionTextStyle) []slack.RichTextSectionElement {
	var out []slack.RichTextSectionElement
	for s != "" {
		start, end := -1, -1
		var span func() []slack.RichTextSectionElement
		consider := func(from, to int, render func() []slack.RichTextSectionElement) {
			if start < 0 || from < start {
				start, end, span = from, to, render
			}
		}

		code := codeSpans(s)
		if len(code) > 0 {
			c := s[code[0][0]:code[0][1]]
			consider(code[0][0], code[0][1], func() []slack.RichTextSectionElement {
				styled := style
				styled.Code = true
				return []slack.RichTextSectionElement{slack.NewRichTextSectionTextElement(strings.Trim(c, "`"), &styled)}
			})
		}
		noCode := maskSpans(s, code)
		links := mdLinkPartsRe.FindAllStringSubmatchIndex(noCode, -1)
		if len(links) > 0 {
			m := links[0]
			label, url := s[m[2]:m[3]], s[m[4]:m[5]]
			consider(m[0], m[1], func() []slack.RichTextSectionElement {
				return []slack.RichTextSectionElement{slack.NewRichTextSectionLinkElement(url, label, stylePointer(style))}
			})
		}
		// A link's target goes first, or a bare URL match runs past its ")" and
		// swallows the delimiter that closes a bold link.
		targets := make([][]int, len(links))
		for i, m := range links {
			targets[i] = []int{m[4], m[5]}
		}
		noTargets := maskSpans(noCode, targets)
		literal := maskSpans(noTargets, literalSpans(noTargets))
		for _, e := range []struct {
			re    *regexp.Regexp
			apply func(*slack.RichTextSectionTextStyle)
		}{
			{mdBoldRe, func(st *slack.RichTextSectionTextStyle) { st.Bold = true }},
			{mdUnderBoldRe, func(st *slack.RichTextSectionTextStyle) { st.Bold = true }},
			{mdStrikeRe, func(st *slack.RichTextSectionTextStyle) { st.Strike = true }},
			{mdItalicRe, func(st *slack.RichTextSectionTextStyle) { st.Italic = true }},
		} {
			if m := e.re.FindStringSubmatchIndex(literal); m != nil {
				inner, apply := s[m[2]:m[3]], e.apply
				consider(m[0], m[1], func() []slack.RichTextSectionElement {
					styled := style
					apply(&styled)
					return inlineElements(inner, styled)
				})
			}
		}

		if start < 0 {
			break
		}
		out = append(out, PlainElements(s[:start], stylePointer(style))...)
		out = append(out, span()...)
		s = s[end:]
	}
	return append(out, PlainElements(s, stylePointer(style))...)
}

// maskSpans hides spans of s from a search without moving what follows them.
func maskSpans(s string, spans [][]int) string {
	return replaceSpans(s, spans, func(span string) string { return strings.Repeat("\x00", len(span)) })
}

func stylePointer(style slack.RichTextSectionTextStyle) *slack.RichTextSectionTextStyle {
	if style == (slack.RichTextSectionTextStyle{}) {
		return nil
	}
	return &style
}

func elementChars(elems []slack.RichTextSectionElement) int {
	n := 0
	for _, elem := range elems {
		switch e := elem.(type) {
		case *slack.RichTextSectionTextElement:
			n += utf8.RuneCountInString(e.Text)
		case *slack.RichTextSectionLinkElement:
			n += utf8.RuneCountInString(e.Text)
		}
	}
	return n
}
