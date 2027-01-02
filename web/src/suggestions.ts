import type { Quest } from './types'

// ルート・納品物の入力候補（datalist）用に、既存クエストに
// 登録済みの値を集める。自由入力も残すため、候補はあくまで
// サジェストで、表記ゆれを減らすのが目的。

export interface QuestSuggestions {
  routes: string[]
  deliveryItems: string[]
}

export function collectQuestSuggestions(quests: Quest[]): QuestSuggestions {
  return {
    routes: uniqueSorted(quests.map((q) => q.route)),
    deliveryItems: uniqueSorted(
      quests.flatMap((q) => (q.delivery ? [q.delivery.item] : [])),
    ),
  }
}

// 前後の空白を落とし、空文字を除いて重複排除し、日本語の
// 読み順に並べる。
function uniqueSorted(values: string[]): string[] {
  const seen = new Set<string>()
  for (const value of values) {
    const trimmed = value.trim()
    if (trimmed !== '') seen.add(trimmed)
  }
  return [...seen].sort((a, b) => a.localeCompare(b, 'ja'))
}
