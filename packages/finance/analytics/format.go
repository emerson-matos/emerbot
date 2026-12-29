package analytics

import (
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/emerson/emerbot/packages/domain"
)

// weekdayNames is the full Portuguese name for each weekday, indexed by
// time.Weekday (0=Sunday). It is used only where this package is already
// writing Portuguese prose — the WhatsApp digest and the bot payload, both of
// which are read aloud. The structured types carry the weekday as a number and
// no label at all: a name is a rendering, and rendering happens at the edge
// that knows which language it is speaking.
var weekdayNames = [daysInWeek]string{"domingo", "segunda", "terça", "quarta", "quinta", "sexta", "sábado"}

// weekdayArticle is "um"/"uma" for each weekday: segunda through sexta are
// -feira and so feminine, domingo and sábado are not. A single hardcoded "uma"
// read "uma domingo" two days a week.
var weekdayArticle = [daysInWeek]string{"um", "uma", "uma", "uma", "uma", "uma", "um"}

// weekdayWithArticle renders "uma terça" / "um domingo".
func weekdayWithArticle(d time.Weekday) string {
	return weekdayArticle[int(d)] + " " + weekdayNames[int(d)]
}

// monthAbbrev mirrors what pt-BR gives for {month: 'short'} — the trailing dot
// included, because that is what the dashboard labels used to show.
var monthAbbrev = [12]string{
	"jan.", "fev.", "mar.", "abr.", "mai.", "jun.",
	"jul.", "ago.", "set.", "out.", "nov.", "dez.",
}

// dayMonthLabel renders "12 de jul." — the short day label used for
// highlights.
func dayMonthLabel(t time.Time) string {
	return fmt.Sprintf("%02d de %s", t.Day(), monthAbbrev[int(t.Month())-1])
}

// monthYearLabel renders "jul. de 2026" — the history chart's bar label.
func monthYearLabel(t time.Time) string {
	return fmt.Sprintf("%s de %d", monthAbbrev[int(t.Month())-1], t.Year())
}

// roundHalfAway rounds half away from zero, matching Math.round for the
// positive values these helpers see and staying symmetric for negatives.
func roundHalfAway(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return math.Round(v)
}

// roundToMoney rounds an average or a scaled amount to a whole centavo, once,
// where it is derived — never again by whoever prints it.
func roundToMoney(centavos float64) domain.Money {
	return domain.Money(roundHalfAway(centavos))
}

// roundToInt is the same rounding for the percentage fields, which are plain ints.
func roundToInt(v float64) int {
	return int(roundHalfAway(v))
}

// pluralDias renders "1 dia" / "N dias".
func pluralDias(n int) string {
	if n == 1 {
		return "1 dia"
	}
	return strconv.Itoa(n) + " dias"
}
