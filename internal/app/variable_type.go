package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/ext/typeexpr"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/convert"

	"github.com/vishu42/openplan/internal/domain"
)

// checkVariableValue reports whether value, decoded with UseNumber, fits the
// variable's declared type, read the way Terraform reads a .tfvars.json value:
// JSON's own shape, then Terraform's conversion, so "3" fits a number and
// "true" a bool, at any depth. Catching a misshapen value here puts the error
// under its field at save, instead of in a plan log minutes later.
func checkVariableValue(variable domain.TemplateVariable, value any) error {
	wantType, ok := variableType(variable.TypeExpression)
	if !ok {
		return nil
	}
	if where, problem := misfit(value, wantType); problem != "" {
		return errors.New(variable.Name + where + ": " + problem)
	}
	return nil
}

// misfit is the first place in value that doesn't fit want, as in [1].size,
// and what is wrong there, in cty's words. Both are empty when all of it fits,
// as null does anywhere.
//
// It looks at each value once. Handing cty the whole value, as Terraform does,
// costs far more than the value's size: with its depth, with the square of a
// list's length, and with a number's digits in a set. What only that would tell
// is left to tofu: whether what stands for an any inside a list, set or map can
// all become one type. Defaults are not applied: they only fill nulls, so they
// can't make a misshapen value fit.
func misfit(value any, want cty.Type) (where, problem string) {
	if want == cty.DynamicPseudoType {
		return "", ""
	}
	switch value := value.(type) {
	case []any:
		var elements []cty.Type
		switch {
		case want.IsTupleType() && want.Length() == len(value):
			elements = want.TupleElementTypes()
		case (want.IsListType() || want.IsSetType()) && mayShareType(want.ElementType(), slices.Values(value)):
			elements = slices.Repeat([]cty.Type{want.ElementType()}, len(value))
		default:
			return "", convert.MismatchMessage(cty.EmptyTuple, want)
		}
		for i, element := range value {
			if where, problem := misfit(element, elements[i]); problem != "" {
				return fmt.Sprintf("[%d]", i) + where, problem
			}
		}
	case map[string]any:
		switch {
		case want.IsObjectType():
			return misfitAttribute(value, want)
		case !want.IsMapType() || !mayShareType(want.ElementType(), maps.Values(value)):
			return "", convert.MismatchMessage(cty.EmptyObject, want)
		}
		for _, key := range slices.Sorted(maps.Keys(value)) {
			if where, problem := misfit(value[key], want.ElementType()); problem != "" {
				return fmt.Sprintf("[%q]", key) + where, problem
			}
		}
	case string:
		if want == cty.Number && len(value) > MaxNumberLength {
			return "", "" // left to tofu: reading it takes time with the square of its digits
		}
		if _, err := convert.Convert(cty.StringVal(value), want); err != nil {
			return "", err.Error()
		}
	case json.Number:
		return "", misfitSimple(cty.Number, want)
	case bool:
		return "", misfitSimple(cty.Bool, want)
	}
	return "", ""
}

// misfitAttribute is misfit for an object and an object type. An attribute the
// type lacks is ignored, as Terraform does.
func misfitAttribute(object map[string]any, want cty.Type) (where, problem string) {
	given := make(map[string]cty.Type, len(object))
	for name := range object {
		name = cty.NormalizeString(name) // as cty did with the type's own
		if wantType, ok := want.AttributeTypes()[name]; ok {
			given[name] = wantType
		}
	}
	// Counted, not looked up one by one: a type can have thousands of optional
	// attributes, and a list as many objects.
	missing := len(want.AttributeTypes()) - len(want.OptionalAttributes())
	for name := range given {
		if !want.AttributeOptional(name) {
			missing--
		}
	}
	if missing > 0 {
		return "", convert.MismatchMessage(cty.Object(given), want)
	}
	for _, name := range slices.Sorted(maps.Keys(object)) {
		if wantType, ok := given[cty.NormalizeString(name)]; ok {
			if where, problem := misfit(object[name], wantType); problem != "" {
				return "." + name + where, problem
			}
		}
	}
	return "", ""
}

// misfitSimple is what is wrong with a number or a bool, got, where want is
// asked for. Either also makes a string.
func misfitSimple(got, want cty.Type) string {
	if want == got || want == cty.String {
		return ""
	}
	return convert.MismatchMessage(got, want)
}

// mayShareType is false when elements, of a list, set or map of want, can't all
// be of one type. Only any asks that of them, and a simple value, a list and an
// object never share one. Anything finer is left to tofu.
func mayShareType(want cty.Type, elements iter.Seq[any]) bool {
	if want != cty.DynamicPseudoType {
		return true
	}
	lists, objects, simple := 0, 0, 0
	for element := range elements {
		switch element.(type) {
		case nil: // of no kind
		case []any:
			lists = 1
		case map[string]any:
			objects = 1
		default:
			simple = 1
		}
	}
	return lists+objects+simple <= 1
}

// MaxNumberLength bounds a config number's text. Reading a number and comparing
// configs at the apply gate both cost time that grows with its digits, and tofu
// keeps only about 154 of them; 1000 characters is far past any real value.
const MaxNumberLength = 1000

// maxConfigValues bounds the values a config holds, every element and member
// at any depth counted. A config is decoded to check it, and every read of a
// stack decodes and compares those of its templates, which takes memory with
// their values: some 4 MB a comparison for 10,000 numbers, and 240 MB for the
// half million a 1 MiB body holds (2027-01-01). A real config holds a few
// hundred values.
const maxConfigValues = 10_000

// CheckConfigSize refuses a config of more than maxConfigValues values. It
// comes before anything decodes the config: that is the cost it bounds.
func CheckConfigSize(config json.RawMessage) error {
	if countValues(config) > maxConfigValues {
		return fieldError(ErrStackTemplateConfigInvalid, IssueTooLong,
			fmt.Sprintf("config can hold at most %d values, counting every element of its lists and maps", maxConfigValues), "config")
	}
	return nil
}

// countValues counts the values inside a JSON object or list, at any depth,
// without decoding it. Each object or list that isn't empty holds one more than
// it has commas.
func countValues(raw []byte) int {
	count := 0
	quoted, opened := false, false
	for i := 0; i < len(raw); i++ {
		switch char := raw[i]; {
		case quoted:
			if char == '\\' {
				i++
			}
			quoted = char != '"'
		case char == ' ', char == '\t', char == '\n', char == '\r':
		default:
			if char == ',' || opened && char != ']' && char != '}' {
				count++
			}
			opened = char == '[' || char == '{'
			quoted = char == '"'
		}
	}
	return count
}

// variableType parses a variable's type expression. An untyped variable is
// any, as in Terraform. A type openplan can't parse is reported as not ok,
// and the value goes unchecked: tofu is the authority on its own syntax and
// will say what's wrong at plan, which beats refusing a value tofu accepts.
//
// So is one longer than a sync accepts, which an earlier release may have
// stored, and one that is slow to parse for its length.
func variableType(typeExpression string) (cty.Type, bool) {
	if strings.TrimSpace(typeExpression) == "" {
		return cty.DynamicPseudoType, true
	}
	if len(typeExpression) > domain.MaxVariableTypeBytes || slowToParse(typeExpression) {
		return cty.NilType, false
	}
	parsingType.Lock()
	defer parsingType.Unlock()
	expression, diags := hclsyntax.ParseExpression([]byte(typeExpression), "type", hcl.InitialPos)
	if diags.HasErrors() {
		return cty.NilType, false
	}
	// The default in optional(type, default) is any expression the template's
	// author wrote, and reading the type would work it out. Nothing here needs
	// it, so it goes first.
	_ = hclsyntax.VisitAll(expression, func(node hclsyntax.Node) hcl.Diagnostics {
		if call, ok := node.(*hclsyntax.FunctionCallExpr); ok && call.Name == "optional" && len(call.Args) == 2 {
			call.Args = call.Args[:1]
		}
		return nil
	})
	wantType, _, diags := typeexpr.TypeConstraintWithDefaults(expression)
	if diags.HasErrors() {
		return cty.NilType, false
	}
	return wantType, true
}

// parsingType has the api parse one type at a time. Parsing takes some 400
// times a type's length in memory, and any number of people can save at once.
var parsingType sync.Mutex

const (
	// maxTypeBytes bounds the types read for one save, all its variables'
	// together. Every other save waits for them, and the most in a public
	// module is 55 KB (2027-01-01).
	maxTypeBytes = 512 << 10
	// maxTypeDepth is three times the deepest type found in public modules: 30,
	// in Azure's caf-enterprise-scale (2027-01-01).
	maxTypeDepth = 100
	// maxTypePieces bounds the pieces of text in a type's defaults, and of names
	// written with ::. The parser joins them one by one, in time with the square
	// of their number. The most in a public module is 26 (2027-01-01).
	maxTypePieces = 1000
)

// slowToParse reports whether text, a type, nests deeper than maxTypeDepth or
// holds more than maxTypePieces. Brackets and templates nest until they close.
// Signs, conditions, splats and a template's directives nest too, and where they
// end takes parsing to know, so each counts for good.
func slowToParse(text string) bool {
	tokens, _ := hclsyntax.LexExpression([]byte(text), "type", hcl.InitialPos)
	depth, pieces := 0, 0
	for _, token := range tokens {
		switch token.Type { //nolint:exhaustive // the other tokens cost no more than their length
		case hclsyntax.TokenQuotedLit, hclsyntax.TokenStringLit, hclsyntax.TokenDoubleColon:
			pieces++
		case hclsyntax.TokenOParen, hclsyntax.TokenOBrack, hclsyntax.TokenOBrace, hclsyntax.TokenTemplateInterp,
			hclsyntax.TokenMinus, hclsyntax.TokenBang, hclsyntax.TokenQuestion, hclsyntax.TokenStar:
			depth++
		case hclsyntax.TokenTemplateControl:
			depth += 2 // one for its closing bracket to take off
		case hclsyntax.TokenCParen, hclsyntax.TokenCBrack, hclsyntax.TokenCBrace, hclsyntax.TokenTemplateSeqEnd:
			depth = max(depth-1, 0)
		}
		if depth > maxTypeDepth || pieces > maxTypePieces {
			return true
		}
	}
	return false
}
