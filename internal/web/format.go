package web

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/jo3-l/lonemark/internal/db"
)

func courseHref(co *db.Course) string        { return "/c/" + co.ID }
func assignmentHref(a *db.Assignment) string { return "/a/" + a.Course.ID + "/" + a.ID }

// courseName drops a leading "CODE: " from the name, since the code is
// shown separately.
func courseName(co *db.Course) string {
	if rest, ok := strings.CutPrefix(co.Name, co.Code+": "); ok && co.Code != "" {
		return rest
	}
	return co.Name
}

// courseLabel is the short name of a course: its code if it has one.
func courseLabel(co *db.Course) string {
	if co.Code != "" {
		return co.Code
	}
	return co.Name
}

// formatPoints prints 10 as "10" and 2.5 as "2.5".
func formatPoints(x float64) string { return strconv.FormatFloat(x, 'f', -1, 64) }

// formatPercent prints 11.5 out of 12.5 as "92%".
func formatPercent(score, points float64) string {
	return fmt.Sprintf("%.0f%%", math.Round(100*score/points))
}

func formatDue(t time.Time) string  { return t.Local().Format("Mon Jan 2, 15:04") }
func formatTime(t time.Time) string { return t.Local().Format("Jan 2, 15:04") }

func timeLeft(d time.Duration) string { return formatDuration(d) + " left" }

// formatDuration prints d roughly, as "5 min", "3 hours" or "2 days".
func formatDuration(d time.Duration) string {
	switch {
	case d < time.Hour:
		return fmt.Sprintf("%d min", int(d.Minutes())+1)
	case d < 48*time.Hour:
		if h := int(d.Hours()); h != 1 {
			return fmt.Sprintf("%d hours", h)
		}
		return "1 hour"
	default:
		return fmt.Sprintf("%d days", int(d.Hours()/24))
	}
}
