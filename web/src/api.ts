import type { Quest, QuestStatus } from './types'

export async function fetchQuests(signal?: AbortSignal): Promise<Quest[]> {
  const res = await fetch('/api/quests', { signal })
  if (!res.ok) {
    throw new Error(`クエストの取得に失敗しました (HTTP ${res.status})`)
  }
  return (await res.json()) as Quest[]
}

export async function updateQuestStatus(
  id: string,
  status: QuestStatus,
): Promise<Quest> {
  const res = await fetch(`/api/quests/${id}`, {
    method: 'PATCH',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ status }),
  })
  if (!res.ok) {
    throw new Error(`状態の更新に失敗しました (HTTP ${res.status})`)
  }
  return (await res.json()) as Quest
}
