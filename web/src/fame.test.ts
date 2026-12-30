import { describe, expect, it } from 'vitest'
import {
  FAME_THRESHOLDS,
  MAX_FAME_LEVEL,
  fameProgress,
  pointsToLevel,
} from './fame'

describe('fameProgress', () => {
  it('0ptはLv1で、次のレベルまで800pt、進捗0%', () => {
    expect(fameProgress(0)).toEqual({
      level: 1,
      toNextLevel: 800,
      percent: 0,
    })
  })

  it('閾値の1pt手前ではレベルが上がらない', () => {
    expect(fameProgress(799)).toEqual({
      level: 1,
      toNextLevel: 1,
      percent: 100,
    })
  })

  it('閾値ちょうどでレベルが上がり、進捗は0%に戻る', () => {
    expect(fameProgress(800)).toEqual({
      level: 2,
      toNextLevel: 1000,
      percent: 0,
    })
    expect(fameProgress(5800).level).toBe(7)
  })

  it('レベル帯の途中では残りptと進捗率を返す', () => {
    // Lv6（4800〜5800）の途中
    expect(fameProgress(4870)).toEqual({
      level: 6,
      toNextLevel: 930,
      percent: 7,
    })
    expect(fameProgress(5300)).toEqual({
      level: 6,
      toNextLevel: 500,
      percent: 50,
    })
  })

  it('上限Lv12の1pt手前はLv11で残り1pt', () => {
    expect(fameProgress(10799)).toEqual({
      level: 11,
      toNextLevel: 1,
      percent: 100,
    })
  })

  it('上限Lv12到達後は残り0pt・進捗100%で頭打ちになる', () => {
    expect(MAX_FAME_LEVEL).toBe(12)
    expect(fameProgress(10800)).toEqual({
      level: 12,
      toNextLevel: 0,
      percent: 100,
    })
    expect(fameProgress(99999)).toEqual({
      level: 12,
      toNextLevel: 0,
      percent: 100,
    })
  })

  it('負数は0ptとして扱う', () => {
    expect(fameProgress(-100)).toEqual(fameProgress(0))
  })

  it('小数は切り捨てる', () => {
    expect(fameProgress(799.9)).toEqual(fameProgress(799))
    expect(fameProgress(800.1).level).toBe(2)
  })

  it('閾値テーブルは単調増加でLv1が0pt', () => {
    expect(FAME_THRESHOLDS[0]).toBe(0)
    for (let i = 1; i < FAME_THRESHOLDS.length; i++) {
      expect(FAME_THRESHOLDS[i]).toBeGreaterThan(FAME_THRESHOLDS[i - 1])
    }
  })
})

describe('pointsToLevel', () => {
  it('指定レベルまでの残りptを返す', () => {
    expect(pointsToLevel(4870, 7)).toBe(930)
    expect(pointsToLevel(4870, 8)).toBe(1930)
    expect(pointsToLevel(0, 12)).toBe(10800)
  })

  it('到達済みのレベルは0を返す', () => {
    expect(pointsToLevel(4870, 6)).toBe(0)
    expect(pointsToLevel(4870, 1)).toBe(0)
    expect(pointsToLevel(10800, 12)).toBe(0)
  })

  it('範囲外のレベルは0を返す', () => {
    expect(pointsToLevel(0, 0)).toBe(0)
    expect(pointsToLevel(0, 13)).toBe(0)
    expect(pointsToLevel(0, -1)).toBe(0)
  })

  it('負数・小数はfameProgressと同じ正規化をする', () => {
    expect(pointsToLevel(-100, 2)).toBe(800)
    expect(pointsToLevel(799.9, 2)).toBe(1)
  })
})
