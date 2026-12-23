// ゲーム内日付（"月/日"）の計算。Go 側の internal/domain/date.go と
// 同じ規則を使う（1か月＝30日として残り日数を出す）。

export const DAYS_PER_MONTH = 30

// 期日までこの日数以内で警告色にする
export const DEADLINE_WARN_DAYS = 7

export interface GameDate {
  month: number
  day: number
}

export function parseGameDate(s: string): GameDate | null {
  const parts = s.split('/')
  if (parts.length !== 2) return null
  const [monthStr, dayStr] = parts
  if (!/^\d+$/.test(monthStr) || !/^\d+$/.test(dayStr)) return null
  const month = Number(monthStr)
  const day = Number(dayStr)
  if (month < 1 || month > 12 || day < 1 || day > DAYS_PER_MONTH) return null
  return { month, day }
}

function ordinal(d: GameDate): number {
  return (d.month - 1) * DAYS_PER_MONTH + d.day
}

// 現在日付から期日までの残り日数（期日当日は 0、超過は負数）。
// どちらかが不正な日付なら null。
export function daysUntil(current: string, deadline: string): number | null {
  const c = parseGameDate(current)
  const d = parseGameDate(deadline)
  if (!c || !d) return null
  return ordinal(d) - ordinal(c)
}

export type DeadlineLevel = 'overdue' | 'warn' | 'ok'

export function deadlineLevel(days: number): DeadlineLevel {
  if (days <= 0) return 'overdue'
  if (days <= DEADLINE_WARN_DAYS) return 'warn'
  return 'ok'
}

export function deadlineLabel(days: number): string {
  if (days < 0) return `期限切れ（${-days}日超過）`
  if (days === 0) return '今日が期日'
  return `あと${days}日`
}
