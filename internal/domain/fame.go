package domain

// FameThresholds holds the cumulative fame points required to reach
// each level: FameThresholds[0] is Lv1, FameThresholds[1] is Lv2, and
// so on. Fame caps at Lv12.
var FameThresholds = []int{
	0,     // Lv1
	800,   // Lv2
	1800,  // Lv3
	2800,  // Lv4
	3800,  // Lv5
	4800,  // Lv6
	5800,  // Lv7
	6800,  // Lv8
	7800,  // Lv9
	8800,  // Lv10
	9800,  // Lv11
	10800, // Lv12
}

// MaxFameLevel is the highest fame level.
const MaxFameLevel = 12

// SeedFameTotal is the author's cumulative fame total in the current
// playthrough, used as the initial value before any data is saved.
const SeedFameTotal = 4870

// FameProgress describes where a cumulative fame total stands.
type FameProgress struct {
	Total       int `json:"total"`
	Level       int `json:"level"`         // 現在のレベル (1..MaxFameLevel)
	ToNextLevel int `json:"to_next_level"` // 次のレベルまであと何ptか (上限到達時は 0)
}

// FameProgressFor returns the fame progress for a cumulative total.
// Negative totals are treated as 0.
func FameProgressFor(total int) FameProgress {
	if total < 0 {
		total = 0
	}
	level := 1
	for lv := 2; lv <= MaxFameLevel; lv++ {
		if total < FameThresholds[lv-1] {
			break
		}
		level = lv
	}
	toNext := 0
	if level < MaxFameLevel {
		toNext = FameThresholds[level] - total
	}
	return FameProgress{Total: total, Level: level, ToNextLevel: toNext}
}

// PointsToLevel returns how many more points are needed to reach the
// given level from this progress. It returns 0 when the level is
// already reached, or when level is outside 1..MaxFameLevel.
func (p FameProgress) PointsToLevel(level int) int {
	if level < 1 || level > MaxFameLevel {
		return 0
	}
	need := FameThresholds[level-1] - p.Total
	if need < 0 {
		return 0
	}
	return need
}
