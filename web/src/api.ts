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
  collectedDelta?: number
}

async function patchQuest(id: string, patch: QuestPatch): Promise<Quest> {
  const headers: Record<string, string> = {
    'Content-Type': 'application/json',
  }
  // サーバー側で FQT_API_TOKEN が設定されている場合に合わせる
  // （ローカル開発専用: .env.local の VITE_API_TOKEN、未設定なら
  // ヘッダーは付けない。VITE_API_TOKEN はビルド後の JS に埋め込ま
  // れるため、公開ビルドには設定しないこと。公開ビルドは PATCH が
  // 401 になり閲覧のみになる）。
  const token = import.meta.env.VITE_API_TOKEN as string | undefined
  if (token) {
    headers['X-API-Token'] = token
  }
  const res = await fetch(`/api/quests/${id}`, {
    method: 'PATCH',
    headers,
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

// 納品個数を現在値からの差分で動かす。複数タブ・連打でも
// サーバー側の現在値に加算されるため、更新が上書きで消えない。
export function updateQuestCollectedDelta(
  id: string,
  delta: number,
): Promise<Quest> {
  return patchQuest(id, { collectedDelta: delta })
}
