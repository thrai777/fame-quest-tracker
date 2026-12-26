import type { Quest, QuestStatus } from './types'

// サーバーの状態世代（インポートのたびに進む）。読み込み系の
// 応答ヘッダーで受け取り、変更系リクエストに添える。世代が
// ずれていたらサーバーは 409 を返すので、置き換え前の画面から
// 新しいデータを上書きすることはない。
let stateGeneration: string | null = null

function noteGeneration(res: Response): void {
  const gen = res.headers.get('X-State-Generation')
  if (gen === null) return
  // 世代は進む一方なので、遅れて届いた古い応答で巻き戻さない
  if (stateGeneration === null || Number(gen) >= Number(stateGeneration)) {
    stateGeneration = gen
  }
}

export class ConflictError extends Error {
  constructor() {
    super('データが更新されています')
    this.name = 'ConflictError'
  }
}

export async function fetchQuests(signal?: AbortSignal): Promise<Quest[]> {
  const res = await fetch('/api/quests', { signal })
  redirectToLoginIfUnauthorized(res)
  if (!res.ok) {
    throw new Error(`クエストの取得に失敗しました (HTTP ${res.status})`)
  }
  noteGeneration(res)
  return (await res.json()) as Quest[]
}

export interface QuestPatch {
  status?: QuestStatus
  collected?: number
  collectedDelta?: number
}

// 認証はGoogleログインのセッションCookie（同一オリジンなので
// fetchに自動で付く）。セッション切れで401が返ったらログインへ。
function authHeaders(): Record<string, string> {
  const headers: Record<string, string> = {
    'Content-Type': 'application/json',
  }
  if (stateGeneration !== null) {
    headers['X-State-Generation'] = stateGeneration
  }
  return headers
}

export function redirectToLoginIfUnauthorized(res: Response): void {
  if (res.status === 401) {
    window.location.href = '/auth/login'
  }
}

async function patchQuest(id: string, patch: QuestPatch): Promise<Quest> {
  const res = await fetch(`/api/quests/${encodeURIComponent(id)}`, {
    method: 'PATCH',
    headers: authHeaders(),
    body: JSON.stringify(patch),
  })
  redirectToLoginIfUnauthorized(res)
  if (res.status === 409) {
    throw new ConflictError()
  }
  if (!res.ok) {
    throw new Error(`クエストの更新に失敗しました (HTTP ${res.status})`)
  }
  noteGeneration(res)
  return (await res.json()) as Quest
}

export interface NewQuest {
  name: string
  points: number
  route: string
  deadline?: string
  note?: string
  delivery?: { item: string; required: number }
}

// クエストを新規作成する。id と status（未受注）はサーバーが付ける。
export async function createQuest(input: NewQuest): Promise<Quest> {
  const res = await fetch('/api/quests', {
    method: 'POST',
    headers: authHeaders(),
    body: JSON.stringify(input),
  })
  redirectToLoginIfUnauthorized(res)
  if (res.status === 409) {
    throw new ConflictError()
  }
  if (!res.ok) {
    // サーバーのエラーメッセージ（バリデーション理由）をそのまま出す
    const data = (await res.json().catch(() => null)) as {
      error?: string
    } | null
    throw new Error(
      data?.error ?? `クエストの作成に失敗しました (HTTP ${res.status})`,
    )
  }
  noteGeneration(res)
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

export async function fetchFameTotal(): Promise<number> {
  const res = await fetch('/api/fame')
  redirectToLoginIfUnauthorized(res)
  if (!res.ok) {
    throw new Error(`名声合計の取得に失敗しました (HTTP ${res.status})`)
  }
  noteGeneration(res)
  const data = (await res.json()) as { total: number }
  return data.total
}

// 編集した時点の世代。保存時に現在値ではなくこれを送ることで、
// インポート後に古い名声合計が新しい世代で受理される競合を防ぐ。
export function currentGeneration(): string | null {
  return stateGeneration
}

export async function updateFameTotal(
  total: number,
  generation: string | null,
): Promise<void> {
  const headers = authHeaders()
  if (generation !== null) {
    headers['X-State-Generation'] = generation
  } else {
    delete headers['X-State-Generation']
  }
  const res = await fetch('/api/fame', {
    method: 'PUT',
    headers,
    body: JSON.stringify({ total }),
  })
  redirectToLoginIfUnauthorized(res)
  if (res.status === 409) {
    throw new ConflictError()
  }
  if (!res.ok) {
    throw new Error(`名声合計の保存に失敗しました (HTTP ${res.status})`)
  }
  noteGeneration(res)
}

export async function fetchCurrentDate(): Promise<string> {
  const res = await fetch('/api/date')
  redirectToLoginIfUnauthorized(res)
  if (!res.ok) {
    throw new Error(`ゲーム内日付の取得に失敗しました (HTTP ${res.status})`)
  }
  noteGeneration(res)
  const data = (await res.json()) as { date: string }
  return data.date
}

// 名声合計と同じく、編集した時点の世代を送る。
export async function updateCurrentDate(
  date: string,
  generation: string | null,
): Promise<void> {
  const headers = authHeaders()
  if (generation !== null) {
    headers['X-State-Generation'] = generation
  } else {
    delete headers['X-State-Generation']
  }
  const res = await fetch('/api/date', {
    method: 'PUT',
    headers,
    body: JSON.stringify({ date }),
  })
  redirectToLoginIfUnauthorized(res)
  if (res.status === 409) {
    throw new ConflictError()
  }
  if (!res.ok) {
    throw new Error(`ゲーム内日付の保存に失敗しました (HTTP ${res.status})`)
  }
  noteGeneration(res)
}

export interface ImportedState {
  fameTotal: number
  currentDate: string
  quests: Quest[]
}

// エクスポートした JSON テキストで全データを置き換え、確定した
// 状態をそのまま返す（再取得に頼らず画面へ反映するため）。
export async function importState(jsonText: string): Promise<ImportedState> {
  const res = await fetch('/api/import', {
    method: 'POST',
    headers: authHeaders(),
    body: jsonText,
  })
  redirectToLoginIfUnauthorized(res)
  if (res.status === 409) {
    throw new ConflictError()
  }
  if (!res.ok) {
    throw new Error(`インポートに失敗しました (HTTP ${res.status})`)
  }
  noteGeneration(res)
  return (await res.json()) as ImportedState
}
