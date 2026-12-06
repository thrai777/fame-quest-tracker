package domain

import (
	"math"
	"testing"
)

func TestFameProgressFor(t *testing.T) {
	cases := []struct {
		total      int
		wantLevel  int
		wantToNext int
	}{
		{0, 1, 800},
		{799, 1, 1},
		{800, 2, 1000},
		{4799, 5, 1},
		{4800, 6, 1000},
		{4870, 6, 930}, // 著者の実績値: Lv6, Lv7まであと930pt
		{5799, 6, 1},
		{5800, 7, 1000},
		{10799, 11, 1},
		{10800, 12, 0},
		{99999, 12, 0},
		{-100, 1, 800},
	}
	for _, c := range cases {
		p := FameProgressFor(c.total)
		if p.Level != c.wantLevel || p.ToNextLevel != c.wantToNext {
			t.Errorf("FameProgressFor(%d) = level %d, toNext %d; want level %d, toNext %d",
				c.total, p.Level, p.ToNextLevel, c.wantLevel, c.wantToNext)
		}
	}
}

func TestFameProgressPointsToLevel(t *testing.T) {
	p := FameProgressFor(4870)
	cases := []struct {
		level int
		want  int
	}{
		{6, 0},    // 到達済み
		{7, 930},  // 次のレベル
		{8, 1930}, // 上級試験のレベル
		{12, 5930},
		{0, 0},  // 範囲外
		{13, 0}, // 範囲外
	}
	for _, c := range cases {
		if got := p.PointsToLevel(c.level); got != c.want {
			t.Errorf("PointsToLevel(%d) = %d; want %d", c.level, got, c.want)
		}
	}
}

func TestDeliverySetCollected(t *testing.T) {
	d := &Delivery{Item: "野菜", Collected: 16, Required: 30}
	cases := []struct {
		input int
		want  int
	}{
		{17, 17},
		{0, 0},
		{-5, 0},   // 下限にクランプ
		{30, 30},  // 上限ちょうど
		{100, 30}, // 上限にクランプ
	}
	for _, c := range cases {
		d.SetCollected(c.input)
		if d.Collected != c.want {
			t.Errorf("SetCollected(%d) = %d; want %d", c.input, d.Collected, c.want)
		}
	}
}

func TestDeliveryAddCollected(t *testing.T) {
	d := &Delivery{Item: "野菜", Collected: 16, Required: 30}
	d.AddCollected(1)
	if d.Collected != 17 {
		t.Errorf("AddCollected(1) = %d; want 17", d.Collected)
	}
	d.AddCollected(100)
	if d.Collected != 30 {
		t.Errorf("AddCollected(100) = %d; want clamp to 30", d.Collected)
	}
	d.AddCollected(-100)
	if d.Collected != 0 {
		t.Errorf("AddCollected(-100) = %d; want clamp to 0", d.Collected)
	}
}

func TestDeliveryAddCollectedHugeDelta(t *testing.T) {
	// math.MaxInt64 をそのまま加算するとオーバーフローして負数に
	// なるため、残り必要数で飽和して Required になること。
	d := &Delivery{Item: "野菜", Collected: 16, Required: 30}
	d.AddCollected(math.MaxInt64)
	if d.Collected != 30 {
		t.Errorf("AddCollected(MaxInt64) = %d; want clamp to 30", d.Collected)
	}
}
