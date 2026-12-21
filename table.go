package main

import (
	"bytes"
	"strings"
	"sync"

	"github.com/yuin/goldmark/v2/ast"
	"github.com/yuin/goldmark/v2/extension"
	"github.com/yuin/goldmark/v2/parser"
	"github.com/yuin/goldmark/v2/text"
	"github.com/yuin/goldmark/v2/util"
)

var markdownParser = parser.New(
	parser.WithExtensions(extension.NewTableParser(), extension.NewLinkifyParser()),
	parser.WithParagraphTransformers(util.Prioritized[parser.ParagraphTransformer](maskCodePipes{}, 150)),
	parser.WithASTTransformers(util.Prioritized[parser.ASTTransformer](restoreCodePipes{}, -1)),
)

type tableScratch struct {
	source []byte
	pipes  []int
}

var tableKey = parser.NewContextKey()
var tableBuffers = sync.Pool{New: func() any { return new(tableScratch) }}

func parseMarkdown(source string) (ast.Node, *tableScratch) {
	if !strings.Contains(source, "|") || !strings.Contains(source, "`") {
		return markdownParser.ParseStringSource(source), nil
	}
	buf := tableBuffers.Get().(*tableScratch)
	buf.source = append(buf.source[:0], source...)
	buf.pipes = buf.pipes[:0]
	ctx := parser.NewContext()
	ctx.Set(tableKey, buf)
	return markdownParser.Parse(buf.source, parser.WithContext(ctx)), buf
}

// Goldmark splits table rows before parsing inline code. Hide pipes without
// shifting source offsets, then restore them before Goldmark decodes escaped pipes.
type maskCodePipes struct{}
type restoreCodePipes struct{}

func (maskCodePipes) Transform(p *ast.Paragraph, _ text.Reader, ctx parser.Context) {
	lines := p.Source()
	buf, _ := ctx.Get(tableKey).(*tableScratch)
	if buf == nil || len(lines) < 2 {
		return
	}
	// Limit the scan to a possible header and its rows. Goldmark validates
	// the delimiter and column count.
	for i := 1; i < len(lines); i++ {
		delim := buf.source[lines[i].Start:lines[i].Stop]
		if len(bytes.TrimLeft(delim, " \t\r\n|:-")) != 0 || bytes.IndexByte(delim, '-') < 0 {
			continue
		}
		buf.maskLine(lines[i-1])
		for _, row := range lines[i+1:] {
			buf.maskLine(row)
		}
		return
	}
}

func (b *tableScratch) maskLine(line text.Segment) {
	// Only commit pending pipes when a matching backtick run closes the span.
	width, pending := 0, len(b.pipes)
	for i := line.Start; i < line.Stop; i++ {
		switch b.source[i] {
		case '\\':
			if width == 0 {
				i++
			}
		case '|':
			if width > 0 && b.source[i-1] != '\\' {
				b.pipes = append(b.pipes, i)
			}
		case '`':
			run := i
			for i+1 < line.Stop && b.source[i+1] == '`' {
				i++
			}
			n := i - run + 1
			if width == 0 {
				width = n
			} else if width == n {
				for _, pos := range b.pipes[pending:] {
					b.source[pos] = '!'
				}
				pending = len(b.pipes)
				width = 0
			}
		}
	}
	b.pipes = b.pipes[:pending]
}

func (restoreCodePipes) Transform(_ *ast.Document, _ text.Reader, ctx parser.Context) {
	if buf, ok := ctx.Get(tableKey).(*tableScratch); ok {
		for _, pos := range buf.pipes {
			buf.source[pos] = '|'
		}
	}
}
