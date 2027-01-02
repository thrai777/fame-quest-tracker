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

// 月・日を分けた数値入力UI（GameDateInput）用に、保存形式
// "月/日" 文字列と月・日の入力欄の値を相互変換する。
// スマホの数字キーボードで「/」を打たずに入力できるようにする
// ためのもので、検証（parseGameDate）と保存形式は変えない。

export interface GameDateInputParts {
  month: string
  day: string
}

// "月/日" を月・日の入力欄の値に分ける。"/" を含まない旧データ
// （「未定」など）や空文字は月の欄にそのまま入れ、不正な値として
// 警告表示の対象になる（数値入力欄では空欄に見える）。
// "7/29/1" のような値は最初の "/" で分け、日の欄が不正になる。
export function splitGameDateInput(value: string): GameDateInputParts {
  const slash = value.indexOf('/')
  if (slash === -1) return { month: value, day: '' }
  return { month: value.slice(0, slash), day: value.slice(slash + 1) }
}

// 月・日の入力欄の値を保存形式 "月/日" に結合する。両方空欄なら
// 空文字（期日なし・クリア）。片方だけ空欄なら "9/" や "/5" の
// ような不正な形式になり、parseGameDate で弾かれる。
// 先行ゼロは落として "09/01" を "9/1" にそろえる。
export function combineGameDateInput(month: string, day: string): string {
  if (month === '' && day === '') return ''
  return `${stripLeadingZeros(month)}/${stripLeadingZeros(day)}`
}

// 月・日の数値入力欄でそのまま表示・編集できる値かどうか。
// 空文字と "数字/数字"（片方空欄・範囲外・符号だけの入力途中を
// 含む）は表示できるが、旧データの自由形式（「未定」「7/29/1」
// など）は数値入力欄では空欄に見えてしまうため、別途クリア
// 操作が要る。
export function isGameDateInputRepresentable(value: string): boolean {
  return value === '' || /^-?\d*\/-?\d*$/.test(value)
}

function stripLeadingZeros(s: string): string {
  return /^\d+$/.test(s) ? String(Number(s)) : s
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
