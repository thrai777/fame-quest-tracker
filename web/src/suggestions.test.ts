import { describe, expect, it } from 'vitest'
import { collectQuestSuggestions } from './suggestions'
import type { Quest } from './types'

function quest(partial: Partial<Quest>): Quest {
  return {
    id: 'q1',
    name: 'クエスト',
    points: 100,
    route: '',
    status: 'in_progress',
    ...partial,
  }
}

describe('collectQuestSuggestions', () => {
  it('既存クエストのルート・納品物を候補にする', () => {
    const suggestions = collectQuestSuggestions([
      quest({
        route: 'カイ編',
        delivery: { item: '野菜', required: 30, collected: 0 },
      }),
      quest({
        route: 'リオ編',
        delivery: { item: '薬草', required: 3, collected: 0 },
      }),
    ])
    expect(suggestions.routes).toEqual(['カイ編', 'リオ編'])
    expect(suggestions.deliveryItems).toEqual(['野菜', '薬草'])
  })

  it('重複と空文字を除き、前後の空白を落とす', () => {
    const suggestions = collectQuestSuggestions([
      quest({ route: 'カイ編' }),
      quest({ route: ' カイ編 ' }),
      quest({ route: '' }),
      quest({ route: '  ' }),
      quest({ delivery: { item: '野菜', required: 1, collected: 0 } }),
      quest({ delivery: { item: '野菜', required: 2, collected: 0 } }),
    ])
    expect(suggestions.routes).toEqual(['カイ編'])
    expect(suggestions.deliveryItems).toEqual(['野菜'])
  })

  it('納品のないクエストからは納品物候補を作らない', () => {
    const suggestions = collectQuestSuggestions([quest({ route: 'カイ編' })])
    expect(suggestions.deliveryItems).toEqual([])
  })

  it('クエストがなければ候補は空', () => {
    expect(collectQuestSuggestions([])).toEqual({
      routes: [],
      deliveryItems: [],
    })
  })
})
