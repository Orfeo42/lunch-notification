package meal

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestKindLabel(t *testing.T) {
	t.Run("lunch label", func(t *testing.T) {
		assert.Equal(t, "Pranzo", Lunch.Label())
	})

	t.Run("dinner label", func(t *testing.T) {
		assert.Equal(t, "Cena", Dinner.Label())
	})

	t.Run("unknown kind falls back to raw value", func(t *testing.T) {
		assert.Equal(t, "snack", Kind("snack").Label())
	})
}
