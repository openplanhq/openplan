package app

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/vishu42/openplan/internal/domain"
)

// stackFields is what someone says of a stack, a new one or one there already.
// An empty slug asks for the one the name gives.
type stackFields struct {
	name, slug string
	tags       map[string]string
}

// on puts the fields on stack, or says everything wrong with them.
func (fields stackFields) on(stack domain.Stack) (domain.Stack, error) {
	if err := fields.validate(); err != nil {
		return domain.Stack{}, err
	}
	stack.Name = strings.TrimSpace(fields.name)
	stack.Slug = cmp.Or(strings.TrimSpace(fields.slug), slugFromName(fields.name))
	stack.Tags = cloneStringMap(fields.tags)
	return stack, nil
}

func (fields stackFields) validate() error {
	var problems []error
	nameBlank := strings.TrimSpace(fields.name) == ""
	if nameBlank {
		problems = append(problems, fieldError(ErrInvalidCommand, IssueRequired, "name is required", "name"))
	}
	switch slug := strings.TrimSpace(fields.slug); {
	case slug != "" && !stackSlug.MatchString(slug):
		problems = append(problems, fieldError(ErrInvalidCommand, IssueInvalidFormat,
			"slug may contain only lowercase letters, digits and hyphens", "slug"))
	// A slug derived from a blank name is already reported as the name.
	case slug == "" && !nameBlank && slugFromName(fields.name) == "":
		problems = append(problems, fieldError(ErrInvalidCommand, IssueInvalidFormat,
			"slug can't be derived from this name; give one", "slug"))
	}
	return errors.Join(append(problems, stackTagProblems(fields.tags)...)...)
}

// explain says which field made the slug another stack has, if that is what
// err is. The store knows only that the slug clashed: when none was given it
// came from the name, so the reason goes there, with both ways out.
func (fields stackFields) explain(err error) error {
	switch {
	case !errors.Is(err, ErrDuplicateStackSlug):
		return err
	case strings.TrimSpace(fields.slug) == "":
		return fieldError(ErrDuplicateStackSlug, IssueDuplicate,
			fmt.Sprintf("Another stack already uses the slug %q, made from this name. Choose another name, or give a slug.", slugFromName(fields.name)), "name")
	default:
		return fieldError(ErrDuplicateStackSlug, IssueDuplicate, "Another stack already uses this slug.", "slug")
	}
}

var (
	stackSlug = regexp.MustCompile(`^[a-z0-9-]+$`)
	tagKey    = regexp.MustCompile(`^[A-Za-z0-9_./:-]+$`)
)

// stackTagProblems names each tag at fault by its key, in the order of the
// keys: a map has none, and the answer should be the same each time.
func stackTagProblems(tags map[string]string) []error {
	var problems []error
	for _, key := range slices.Sorted(maps.Keys(tags)) {
		switch trimmed := strings.TrimSpace(key); {
		case trimmed == "":
			problems = append(problems, fieldError(ErrInvalidCommand, IssueRequired, "a tag needs a key", "tags", key))
		case !tagKey.MatchString(trimmed):
			problems = append(problems, fieldError(ErrInvalidCommand, IssueInvalidFormat,
				"a key may contain only letters, digits and - _ . / :", "tags", key))
		}
		if strings.ContainsFunc(strings.TrimSpace(tags[key]), func(r rune) bool { return r < 0x20 || r == 0x7f }) {
			problems = append(problems, fieldError(ErrInvalidCommand, IssueInvalidFormat,
				"a value can't hold a tab or another control character", "tags", key))
		}
	}
	return problems
}
