package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/ext/typeexpr"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/convert"
	"github.com/zclconf/go-cty/cty/gocty"
	ctyjson "github.com/zclconf/go-cty/cty/json"

	"github.com/vishu42/openplan/internal/domain"
)

// checkVariableValue reports whether raw fits the variable's declared type,
// read the way Terraform reads a .tfvars.json value: JSON's own shape, then
// Terraform's conversion, so "3" fits a number and "true" a bool, at any
// depth. Catching a misshapen value here puts the error under its field at
// save, instead of in a plan log minutes later.
func checkVariableValue(variable domain.TemplateVariable, raw json.RawMessage) error {
	wantType, ok := variableType(variable.TypeExpression)
	if !ok {
		return nil
	}

	impliedType, err := ctyjson.ImpliedType(raw)
	if err != nil {
		return fmt.Errorf("%s: %w", variable.Name, err)
	}
	value, err := ctyjson.Unmarshal(raw, impliedType)
	if err != nil {
		return fmt.Errorf("%s: %w", variable.Name, err)
	}
	// Defaults are not applied: they only fill nulls, so they can't make a
	// misshapen value fit.
	if _, err := convert.Convert(value, wantType); err != nil {
		return errors.New(describeConversionError(variable.Name, err))
	}
	return nil
}

// maxConfigValues bounds the values a config holds, every element and member
// at any depth counted, so checkVariableValue's cost stays bounded. To check
// a list, or a set or map of any, cty unifies its element types by comparing
// every pair, so the time grows with the square of its length (#736): 10,000
// numbers took 0.4s as a list(number) and 0.85s as a list(any), 40,000 took
// 6.7s, and the half million a 1 MiB body holds never finished. The count is
// across the whole config, not per variable, or a template declaring many
// lists would multiply it. A real config holds a few hundred values.
const maxConfigValues = 10_000

// countValues counts the values inside a decoded JSON value, at any depth.
func countValues(value any) int {
	count := 0
	switch value := value.(type) {
	case []any:
		for _, item := range value {
			count += 1 + countValues(item)
		}
	case map[string]any:
		for _, item := range value {
			count += 1 + countValues(item)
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
// stored, and one nested deeper than maxTypeDepth.
func variableType(typeExpression string) (cty.Type, bool) {
	if strings.TrimSpace(typeExpression) == "" {
		return cty.DynamicPseudoType, true
	}
	if len(typeExpression) > domain.MaxVariableTypeBytes || nestsDeeper(typeExpression, maxTypeDepth) {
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

// maxTypeDepth is three times the deepest type found in public modules: 30, in
// Azure's caf-enterprise-scale (2027-01-01).
const maxTypeDepth = 100

// nestsDeeper reports whether parsing text, an expression, would go deeper than
// limit. Brackets and templates nest until they close. Signs, conditions, splats
// and a template's directives nest too, and where they end takes parsing to
// know, so each counts for good: a type with that many goes unchecked.
func nestsDeeper(text string, limit int) bool {
	tokens, _ := hclsyntax.LexExpression([]byte(text), "type", hcl.InitialPos)
	depth := 0
	for _, token := range tokens {
		switch token.Type { //nolint:exhaustive // the other tokens don't nest
		case hclsyntax.TokenOParen, hclsyntax.TokenOBrack, hclsyntax.TokenOBrace, hclsyntax.TokenTemplateInterp,
			hclsyntax.TokenMinus, hclsyntax.TokenBang, hclsyntax.TokenQuestion, hclsyntax.TokenStar:
			depth++
		case hclsyntax.TokenTemplateControl:
			depth += 2 // one for its closing bracket to take off
		case hclsyntax.TokenCParen, hclsyntax.TokenCBrack, hclsyntax.TokenCBrace, hclsyntax.TokenTemplateSeqEnd:
			depth = max(depth-1, 0)
		}
		if depth > limit {
			return true
		}
	}
	return false
}

// describeConversionError phrases a conversion failure as name, then the
// path inside the value, then cty's message: "subnets[1]: a number is
// required".
func describeConversionError(name string, err error) string {
	var pathErr cty.PathError
	if !errors.As(err, &pathErr) {
		return name + ": " + err.Error()
	}
	return name + formatValuePath(pathErr.Path) + ": " + pathErr.Error()
}

func formatValuePath(path cty.Path) string {
	var out strings.Builder
	for _, step := range path {
		switch step := step.(type) {
		case cty.GetAttrStep:
			out.WriteString("." + step.Name)
		case cty.IndexStep:
			key := step.Key
			switch {
			case !key.IsKnown() || key.IsNull():
				return out.String()
			case key.Type() == cty.String:
				fmt.Fprintf(&out, "[%q]", key.AsString())
			case key.Type() == cty.Number:
				var index int
				if gocty.FromCtyValue(key, &index) != nil {
					return out.String()
				}
				fmt.Fprintf(&out, "[%d]", index)
			default:
				// A set element is keyed by its own value; naming it adds
				// nothing the reader can act on.
				return out.String()
			}
		}
	}
	return out.String()
}
