package events

import (
	"github.com/sahil87/gig/internal/jsonedit"
	"github.com/sahil87/gig/internal/tomledit"
)

const (
	jObject = jsonedit.Object
	jArray  = jsonedit.Array

	tomlNoString = tomledit.NoString
)

var (
	objNode          = jsonedit.Obj
	strNode          = jsonedit.Str
	rawNode          = jsonedit.Raw
	jsonQuote        = jsonedit.Quote
	parseJSON        = jsonedit.Parse
	parseEmptyObject = jsonedit.ParseEmptyObject
	canonicalNode    = jsonedit.Canonical

	tomlBasicString           = tomledit.BasicString
	tomlLineText              = tomledit.LineText
	decodeTOMLValueString     = tomledit.DecodeValueString
	decodeTOMLMultilineString = tomledit.DecodeMultilineString
	parseTOMLTableHeader      = tomledit.ParseTableHeader
	scanTOMLStrings           = tomledit.ScanStrings
)

type jsoneditNode = jsonedit.Node

func encodeJSON(n *jsonedit.Node, unit string, trailingNewline bool) ([]byte, error) {
	return jsonedit.Encode(n, unit, trailingNewline, MaxConfigSize)
}

func scalarString(n *jsonedit.Node) string { return n.ScalarString() }

func tomlOutsideMultiline(lines []string) ([]bool, error) {
	ctx, err := tomledit.Contexts(lines)
	return ctx.Outside, err
}
