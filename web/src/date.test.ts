import { describe, expect, it } from 'vitest'
import {
  DEADLINE_WARN_DAYS,
  daysUntil,
  deadlineLabel,
  deadlineLevel,
  parseGameDate,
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
