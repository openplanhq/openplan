package domain_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/vishu42/openplan/internal/domain"
)

func TestRandomID_IsPrefixThenThirtyTwoHexCharacters(t *testing.T) {
	// 16 random bytes, hex-encoded, are 32 characters.
	id := domain.RandomID[domain.TemplateRunID]("run")

	assert.Regexp(t, `^run_[0-9a-f]{32}$`, string(id))
}

func TestRandomID_TwoCallsDiffer(t *testing.T) {
	first := domain.RandomID[domain.StackID]("stack")
	second := domain.RandomID[domain.StackID]("stack")

	assert.NotEqual(t, first, second)
}
