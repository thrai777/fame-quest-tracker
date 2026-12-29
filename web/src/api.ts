import type { Quest, QuestStatus } from './types'

export class ConflictError extends Error {
  constructor() {
    super('データが更新されています')
    this.name = 'ConflictError'
  }
}

export async function fetchQuests(signal?: AbortSignal): Promise<Quest[]> {
  const res = await fetch('/api/quests', { signal })
  redirectToLoginIfUnauthorized(res)
  noteGeneration(res)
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

export interface QuestEdit {
  // 編集フィールド。指定したものだけが書き換わる。deadline は
  // 空文字でクリア、delivery は null で納品を削除する
  name?: string
  points?: number
  route?: string
  deadline?: string
  note?: string
  delivery?: { item: string; required: number } | null
  // 編集開始時点の値（変更するフィールド分）。サーバー側で
  // 現在値と照合され、同じフィールドが先に更新されていたら
  // 409になる（2タブ同時編集の後勝ち上書き防止）
  base?: Omit<QuestEdit, 'base'>
}

// 認証はGoogleログインのセッションCookie（同一オリジンなので
// fetchに自動で付く）。セッション切れで401が返ったらログインへ。
function authHeaders(): Record<string, string> {
  return { 'Content-Type': 'application/json' }
}

// 状態の世代（X-State-Generation）。全データが置き換わった
// （旧版のインポートや手動復元）あとに、置換前の画面からの
// 変更をサーバーが409で弾けるよう、応答で受け取った値を覚えて
// 変更系リクエストに付ける。409後の再取得で新しい値に更新される。
let stateGeneration: number | null = null

function noteGeneration(res: Response): void {
  const value = res.headers.get('X-State-Generation')
  if (value === null) return
  const parsed = Number(value)
  if (Number.isInteger(parsed)) stateGeneration = parsed
}

function mutationHeaders(): Record<string, string> {
  const headers = authHeaders()
  if (stateGeneration !== null) {
    headers['X-State-Generation'] = String(stateGeneration)
  }
  return headers
}

export function redirectToLoginIfUnauthorized(res: Response): void {
  if (res.status === 401) {
    window.location.href = '/auth/login'
  }
}

// クエスト変更の結果。名声合計はサーバーが状態遷移から自動で
// 加減算し、応答ヘッダー（X-Fame-Total / X-Fame-Delta）で返す。
// fameTotal が null なのは旧版サーバー（ヘッダー無し）の応答で、
// その場合は画面の名声表示をそのままにする。
export interface QuestMutationResult {
  quest: Quest
  fameTotal: number | null
  fameDelta: number
}

function fameFromHeaders(res: Response): {
  fameTotal: number | null
  fameDelta: number
} {
  const total = res.headers.get('X-Fame-Total')
  const delta = res.headers.get('X-Fame-Delta')
  const parsedTotal = total === null ? NaN : Number(total)
  const parsedDelta = delta === null ? NaN : Number(delta)
  return {
    fameTotal: Number.isInteger(parsedTotal) ? parsedTotal : null,
    fameDelta: Number.isInteger(parsedDelta) ? parsedDelta : 0,
  }
}

async function patchQuest(
  id: string,
  patch: QuestPatch,
): Promise<QuestMutationResult> {
  const res = await fetch(`/api/quests/${encodeURIComponent(id)}`, {
    method: 'PATCH',
    headers: mutationHeaders(),
    body: JSON.stringify(patch),
  })
  redirectToLoginIfUnauthorized(res)
  noteGeneration(res)
  if (res.status === 409) {
    throw new ConflictError()
  }
  if (!res.ok) {
    const data = (await res.json().catch(() => null)) as {
      error?: string
    } | null
    throw new Error(
      data?.error ?? `クエストの更新に失敗しました (HTTP ${res.status})`,
    )
  }
  return { quest: (await res.json()) as Quest, ...fameFromHeaders(res) }
}

export interface NewQuest {
  name: string
  points: number
  route: string
  deadline?: string
  note?: string
  delivery?: { item: string; required: number }
  // 結果不明の作成を再送しても重複しないよう、同じ送信内容には
  // 同じキーを付ける（サーバーがキーからidを導出する）
  idempotencyKey?: string
}

// クエストを新規作成する。id と status（未受注）はサーバーが付ける。
export async function createQuest(input: NewQuest): Promise<Quest> {
  const res = await fetch('/api/quests', {
    method: 'POST',
    headers: mutationHeaders(),
    body: JSON.stringify(input),
  })
  redirectToLoginIfUnauthorized(res)
  noteGeneration(res)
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
  return (await res.json()) as Quest
}

// クエストの内容（名前・ポイント・ルート・期日・メモ・納品）を
// 編集する。納品を編集しても集めた個数は保持される（新しい
// 必要数でクランプ）。PUTなのは、旧版が未知フィールドを無視して
// 一部だけ適用するのを避けるため（旧版にPUTルートはなく405）。
export async function editQuest(
  id: string,
  edit: QuestEdit,
): Promise<QuestMutationResult> {
  const res = await fetch(`/api/quests/${encodeURIComponent(id)}`, {
    method: 'PUT',
    headers: mutationHeaders(),
    body: JSON.stringify(edit),
  })
  redirectToLoginIfUnauthorized(res)
  noteGeneration(res)
  if (res.status === 409) {
    throw new ConflictError()
  }
  if (!res.ok) {
    const data = (await res.json().catch(() => null)) as {
      error?: string
    } | null
    throw new Error(
      data?.error ?? `クエストの編集に失敗しました (HTTP ${res.status})`,
    )
  }
  return { quest: (await res.json()) as Quest, ...fameFromHeaders(res) }
}

// クエストを削除する。既に無いidは404でエラーになる。完了済み
// クエストの削除では名声が減算されるため、結果に名声の変化が入る。
export async function deleteQuest(id: string): Promise<QuestMutationResult> {
  const res = await fetch(`/api/quests/${encodeURIComponent(id)}`, {
    method: 'DELETE',
    headers: mutationHeaders(),
  })
  redirectToLoginIfUnauthorized(res)
  noteGeneration(res)
  if (res.status === 409) {
    throw new ConflictError()
  }
  if (!res.ok) {
    const data = (await res.json().catch(() => null)) as {
      error?: string
    } | null
    throw new Error(
      data?.error ?? `クエストの削除に失敗しました (HTTP ${res.status})`,
    )
  }
  return { quest: (await res.json()) as Quest, ...fameFromHeaders(res) }
}

export function updateQuestStatus(
  id: string,
  status: QuestStatus,
): Promise<QuestMutationResult> {
  return patchQuest(id, { status })
}

export function updateQuestCollected(
  id: string,
  collected: number,
): Promise<QuestMutationResult> {
  return patchQuest(id, { collected })
}

// 納品個数を現在値からの差分で動かす。複数タブ・連打でも
// サーバー側の現在値に加算されるため、更新が上書きで消えない。
// item は表示していた納品物で、別タブで品目が変わっていたら
// 409になる（旧品目への操作が新品目に適用されない）。
export async function updateQuestCollectedDelta(
  id: string,
  delta: number,
  item: string,
): Promise<QuestMutationResult> {
  const res = await fetch(
    `/api/quests/${encodeURIComponent(id)}/collected-delta`,
    {
      method: 'POST',
      headers: mutationHeaders(),
      body: JSON.stringify({ delta, item }),
    },
  )
  redirectToLoginIfUnauthorized(res)
  noteGeneration(res)
  if (res.status === 409) {
    throw new ConflictError()
  }
  if (!res.ok) {
    const data = (await res.json().catch(() => null)) as {
      error?: string
    } | null
    throw new Error(
      data?.error ?? `クエストの更新に失敗しました (HTTP ${res.status})`,
    )
  }
  return { quest: (await res.json()) as Quest, ...fameFromHeaders(res) }
}

export async function fetchFameTotal(): Promise<number> {
  const res = await fetch('/api/fame')
  redirectToLoginIfUnauthorized(res)
  noteGeneration(res)
  if (!res.ok) {
    throw new Error(`名声合計の取得に失敗しました (HTTP ${res.status})`)
  }
  const data = (await res.json()) as { total: number }
  return data.total
}

export async function updateFameTotal(total: number): Promise<void> {
  const res = await fetch('/api/fame', {
    method: 'PUT',
    headers: mutationHeaders(),
    body: JSON.stringify({ total }),
  })
  redirectToLoginIfUnauthorized(res)
  noteGeneration(res)
  if (res.status === 409) {
    throw new ConflictError()
  }
  if (!res.ok) {
    throw new Error(`名声合計の保存に失敗しました (HTTP ${res.status})`)
  }
}

export async function fetchCurrentDate(): Promise<string> {
  const res = await fetch('/api/date')
  redirectToLoginIfUnauthorized(res)
  noteGeneration(res)
  if (!res.ok) {
    throw new Error(`ゲーム内日付の取得に失敗しました (HTTP ${res.status})`)
  }
  const data = (await res.json()) as { date: string }
  return data.date
}

export async function updateCurrentDate(date: string): Promise<void> {
  const res = await fetch('/api/date', {
    method: 'PUT',
    headers: mutationHeaders(),
    body: JSON.stringify({ date }),
  })
  redirectToLoginIfUnauthorized(res)
  noteGeneration(res)
  if (res.status === 409) {
    throw new ConflictError()
  }
  if (!res.ok) {
    throw new Error(`ゲーム内日付の保存に失敗しました (HTTP ${res.status})`)
  }
}
