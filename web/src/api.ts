import type { Quest, QuestStatus } from './types'

export async function fetchQuests(signal?: AbortSignal): Promise<Quest[]> {
  const res = await fetch('/api/quests', { signal })
  if (!res.ok) {
    throw new Error(`クエストの取得に失敗しました (HTTP ${res.status})`)
  }
  return (await res.json()) as Quest[]
}

export interface QuestPatch {
  status?: QuestStatus
  collected?: number
}

async function patchQuest(id: string, patch: QuestPatch): Promise<Quest> {
  const res = await fetch(`/api/quests/${id}`, {
    method: 'PATCH',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(patch),
  })
  if (!res.ok) {
    throw new Error(`クエストの更新に失敗しました (HTTP ${res.status})`)
  }
  return (await res.json()) as Quest
}

export function updateQuestStatus(
  id: string,
  status: QuestStatus,
): Promise<Quest> {
  return patchQuest(id, { status })
}

export function updateQuestCollected(
  id: string,
  collected: number,
): Promise<Quest> {
  return patchQuest(id, { collected })
}
