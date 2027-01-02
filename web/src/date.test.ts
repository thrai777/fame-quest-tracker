import { describe, expect, it } from 'vitest'
import {
  combineGameDateInput,
  DEADLINE_WARN_DAYS,
  daysUntil,
  deadlineLabel,
  deadlineLevel,
  isGameDateInputRepresentable,
  parseGameDate,
  splitGameDateInput,
} from './date'

describe('parseGameDate', () => {
  it('"月/日"形式をパースする', () => {
    expect(parseGameDate('7/29')).toEqual({ month: 7, day: 29 })
    expect(parseGameDate('1/1')).toEqual({ month: 1, day: 1 })
    expect(parseGameDate('12/30')).toEqual({ month: 12, day: 30 })
  })

  it('範囲外の月・日はnullを返す（1か月=30日）', () => {
    expect(parseGameDate('0/1')).toBeNull()
    expect(parseGameDate('13/1')).toBeNull()
    expect(parseGameDate('1/0')).toBeNull()
    expect(parseGameDate('1/31')).toBeNull()
  })

  it('形式が違う文字列はnullを返す', () => {
    expect(parseGameDate('')).toBeNull()
    expect(parseGameDate('未定')).toBeNull()
    expect(parseGameDate('7-29')).toBeNull()
    expect(parseGameDate('7/29/1')).toBeNull()
    expect(parseGameDate('7/')).toBeNull()
    expect(parseGameDate('/29')).toBeNull()
    expect(parseGameDate(' 7/29')).toBeNull()
    expect(parseGameDate('-1/5')).toBeNull()
    expect(parseGameDate('7.5/1')).toBeNull()
  })
})

describe('daysUntil', () => {
  it('期日当日は0、翌日は1、前日は-1', () => {
    expect(daysUntil('7/29', '7/29')).toBe(0)
    expect(daysUntil('7/29', '7/30')).toBe(1)
    expect(daysUntil('7/29', '7/28')).toBe(-1)
  })

  it('月またぎは1か月=30日で計算する', () => {
    expect(daysUntil('7/29', '8/1')).toBe(2)
    expect(daysUntil('7/30', '8/1')).toBe(1)
    expect(daysUntil('7/29', '9/1')).toBe(32)
    expect(daysUntil('12/30', '1/1')).toBe(-359)
  })

  it('どちらかが不正な日付ならnullを返す', () => {
    expect(daysUntil('未定', '9/1')).toBeNull()
    expect(daysUntil('7/29', '未定')).toBeNull()
    expect(daysUntil('', '')).toBeNull()
  })
})

describe('deadlineLevel', () => {
  it('当日・超過はoverdue', () => {
    expect(deadlineLevel(0)).toBe('overdue')
    expect(deadlineLevel(-1)).toBe('overdue')
    expect(deadlineLevel(-30)).toBe('overdue')
  })

  it('警告日数以内はwarn、境界ちょうどを含む', () => {
    expect(DEADLINE_WARN_DAYS).toBe(7)
    expect(deadlineLevel(1)).toBe('warn')
    expect(deadlineLevel(7)).toBe('warn')
  })

  it('警告日数を超えればok', () => {
    expect(deadlineLevel(8)).toBe('ok')
    expect(deadlineLevel(32)).toBe('ok')
  })
})

describe('deadlineLabel', () => {
  it('超過・当日・残り日数の文言を返す', () => {
    expect(deadlineLabel(-3)).toBe('期限切れ（3日超過）')
    expect(deadlineLabel(0)).toBe('今日が期日')
    expect(deadlineLabel(1)).toBe('あと1日')
    expect(deadlineLabel(32)).toBe('あと32日')
  })
})

describe('splitGameDateInput / combineGameDateInput', () => {
  it('"月/日"を月・日に分け、結合で元に戻る', () => {
    expect(splitGameDateInput('7/29')).toEqual({ month: '7', day: '29' })
    expect(splitGameDateInput('12/1')).toEqual({ month: '12', day: '1' })
    expect(combineGameDateInput('7', '29')).toBe('7/29')
    expect(combineGameDateInput('12', '1')).toBe('12/1')
  })

  it('両方空欄は空文字（期日なし・クリア）になる', () => {
    expect(splitGameDateInput('')).toEqual({ month: '', day: '' })
    expect(combineGameDateInput('', '')).toBe('')
  })

  it('片方だけの入力は不正な形式になり検証で弾かれる', () => {
    expect(combineGameDateInput('9', '')).toBe('9/')
    expect(combineGameDateInput('', '5')).toBe('/5')
    expect(parseGameDate(combineGameDateInput('9', ''))).toBeNull()
    expect(parseGameDate(combineGameDateInput('', '5'))).toBeNull()
  })

  it('範囲外の月・日は結合しても検証で弾かれる', () => {
    expect(parseGameDate(combineGameDateInput('13', '1'))).toBeNull()
    expect(parseGameDate(combineGameDateInput('1', '31'))).toBeNull()
    expect(parseGameDate(combineGameDateInput('0', '1'))).toBeNull()
  })

  it('先行ゼロは落として保存形式にそろえる', () => {
    expect(combineGameDateInput('09', '01')).toBe('9/1')
    expect(combineGameDateInput('00', '05')).toBe('0/5')
  })

  it('旧データの自由形式は月の欄に入り、不正として扱われる', () => {
    expect(splitGameDateInput('未定')).toEqual({ month: '未定', day: '' })
    expect(splitGameDateInput('7/29/1')).toEqual({ month: '7', day: '29/1' })
    expect(parseGameDate('未定')).toBeNull()
  })

  it('数値入力欄で表示できる値かどうかを判定する', () => {
    // 空欄・通常値・入力途中（片方空欄・範囲外）は表示できる
    expect(isGameDateInputRepresentable('')).toBe(true)
    expect(isGameDateInputRepresentable('9/1')).toBe(true)
    expect(isGameDateInputRepresentable('9/')).toBe(true)
    expect(isGameDateInputRepresentable('/5')).toBe(true)
    expect(isGameDateInputRepresentable('13/31')).toBe(true)
    // 符号だけの入力途中（badInputの代替値）も表示扱いにする
    expect(isGameDateInputRepresentable('-/')).toBe(true)
    expect(isGameDateInputRepresentable('-1/5')).toBe(true)
    // 旧データの自由形式は表示できない（クリア操作が要る）
    expect(isGameDateInputRepresentable('未定')).toBe(false)
    expect(isGameDateInputRepresentable('7/29/1')).toBe(false)
    expect(isGameDateInputRepresentable('7.5/1')).toBe(false)
    expect(isGameDateInputRepresentable(' 7/29')).toBe(false)
  })
})
