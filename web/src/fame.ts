// 名声レベルの計算。Go 側の internal/domain/fame.go と同じテーブルを使う。

// 各レベルに必要な累計名声pt（index 0 が Lv1）。上限は Lv12。
export const FAME_THRESHOLDS = [
  0, 800, 1800, 2800, 3800, 4800, 5800, 6800, 7800, 8800, 9800, 10800,
]

export const MAX_FAME_LEVEL = FAME_THRESHOLDS.length

export interface FameProgress {
  level: number
  toNextLevel: number // 次のレベルまであと何ptか（上限到達時は 0）
  percent: number // 現レベル帯の中での進捗率 0〜100（上限到達時は 100）
}

export function fameProgress(total: number): FameProgress {
  const t = Math.max(0, Math.floor(total))
  let level = 1
  for (let lv = 2; lv <= MAX_FAME_LEVEL; lv++) {
    if (t < FAME_THRESHOLDS[lv - 1]) break
    level = lv
  }
  const toNextLevel = level < MAX_FAME_LEVEL ? FAME_THRESHOLDS[level] - t : 0
  const percent =
    level < MAX_FAME_LEVEL
      ? Math.min(
          100,
          Math.round(
            ((t - FAME_THRESHOLDS[level - 1]) /
              (FAME_THRESHOLDS[level] - FAME_THRESHOLDS[level - 1])) *
              100,
          ),
        )
      : 100
  return { level, toNextLevel, percent }
}

// 指定レベルまであと何ptか（到達済み・範囲外は 0）。
// fameProgress と同じ正規化（負数は 0、小数は切り捨て）を使う。
export function pointsToLevel(total: number, level: number): number {
  if (level < 1 || level > MAX_FAME_LEVEL) return 0
  const t = Math.max(0, Math.floor(total))
  return Math.max(0, FAME_THRESHOLDS[level - 1] - t)
}
