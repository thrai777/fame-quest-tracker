package domain

import "testing"

func TestParseGameDate(t *testing.T) {
	valid := map[string]GameDate{
		"9/1":   {Month: 9, Day: 1},
		"09/01": {Month: 9, Day: 1},
		"1/30":  {Month: 1, Day: 30},
		"12/30": {Month: 12, Day: 30},
	}
	for s, want := range valid {
		got, ok := ParseGameDate(s)
		if !ok || got != want {
			t.Errorf("ParseGameDate(%q) = %v, %v; want %v, true", s, got, ok, want)
		}
	}
	invalid := []string{
		"", "9", "9/", "/1", "9/1/2", "0/1", "13/1", "9/0", "9/31",
		"a/b", " 9/1", "9/1 ", "+9/1", "9.0/1", "-9/1",
	}
	for _, s := range invalid {
		if _, ok := ParseGameDate(s); ok {
			t.Errorf("ParseGameDate(%q) unexpectedly ok", s)
		}
	}
}

func TestGameDateString(t *testing.T) {
	d, _ := ParseGameDate("09/01")
	if d.String() != "9/1" {
		t.Errorf("String() = %q; want %q", d.String(), "9/1")
	}
}

func TestDaysUntil(t *testing.T) {
	cases := []struct {
		current, deadline string
		want              int
	}{
		{"7/29", "9/1", 32}, // 7/29 -> 8/29 is 30 days, +2 to 9/1
		{"9/1", "9/1", 0},
		{"9/2", "9/1", -1},
		{"8/30", "9/1", 1},
		{"1/1", "12/30", 359},
	}
	for _, c := range cases {
		current, _ := ParseGameDate(c.current)
		deadline, _ := ParseGameDate(c.deadline)
		if got := DaysUntil(current, deadline); got != c.want {
			t.Errorf("DaysUntil(%s, %s) = %d; want %d", c.current, c.deadline, got, c.want)
		}
	}
}
