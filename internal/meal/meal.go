package meal

import "time"

type Kind string

const (
	Lunch  Kind = "lunch"
	Dinner Kind = "dinner"
)

type Meal struct {
	Kind Kind
	Dish string
}

type DayPlan struct {
	Day   time.Time
	Meals []Meal
}

func (k Kind) Label() string {
	switch k {
	case Lunch:
		return "Pranzo"
	case Dinner:
		return "Cena"
	default:
		return string(k)
	}
}
