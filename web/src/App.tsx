import { useEffect, useState } from 'react'
import './App.css'
import { fetchQuests, updateQuestStatus } from './api'
import type { Quest, QuestStatus } from './types'

const STATUS_LABEL: Record<QuestStatus, string> = {
  not_accepted: '未受注',
  in_progress: '進行中',
  completed: '完了',
  failed: '失敗',
}

const STATUS_OPTIONS = Object.keys(STATUS_LABEL) as QuestStatus[]

function DeliveryProgress({ quest }: { quest: Quest }) {
  const d = quest.delivery
  if (!d) return null
  const remaining = Math.max(d.required - d.collected, 0)
  const percent = Math.min(100, Math.round((d.collected / d.required) * 100))
  return (
    <div className="delivery">
      <div className="delivery-text">
        {d.item} {d.collected}/{d.required}
        {remaining > 0 ? `（あと ${remaining}）` : '（納品可能）'}
      </div>
      <div
        className="progress"
        role="progressbar"
        aria-label={`${quest.name}：${d.item}の納品進捗 ${d.collected}/${d.required}`}
        aria-valuenow={percent}
        aria-valuemin={0}
        aria-valuemax={100}
      >
        <div className="progress-bar" style={{ width: `${percent}%` }} />
      </div>
    </div>
  )
}

interface QuestCardProps {
  quest: Quest
  updating: boolean
  onStatusChange: (quest: Quest, status: QuestStatus) => void
}

function QuestCard({ quest, updating, onStatusChange }: QuestCardProps) {
  return (
    <li className="quest-card">
      <div className="quest-head">
        <span className="quest-name">{quest.name}</span>
        <select
          className={`status status-select status-${quest.status}`}
          aria-label={`${quest.name}の状態`}
          value={quest.status}
          disabled={updating}
          onChange={(e) => onStatusChange(quest, e.target.value as QuestStatus)}
        >
          {STATUS_OPTIONS.map((s) => (
            <option key={s} value={s}>
              {STATUS_LABEL[s]}
            </option>
          ))}
        </select>
      </div>
      <div className="quest-meta">
        <span>{quest.points} pt</span>
        <span>{quest.route}</span>
        {quest.deadline && <span>期日: {quest.deadline}</span>}
      </div>
      {quest.note && <div className="quest-note">{quest.note}</div>}
      <DeliveryProgress quest={quest} />
    </li>
  )
}

export default function App() {
  const [quests, setQuests] = useState<Quest[]>([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [updatingIds, setUpdatingIds] = useState<Set<string>>(() => new Set())
  const [updateError, setUpdateError] = useState<string | null>(null)

  useEffect(() => {
    const controller = new AbortController()
    fetchQuests(controller.signal)
      .then((data) => {
        setQuests(data)
        setLoading(false)
      })
      .catch((e: unknown) => {
        if (e instanceof DOMException && e.name === 'AbortError') return
        setError(e instanceof Error ? e.message : '不明なエラーが発生しました')
        setLoading(false)
      })
    return () => controller.abort()
  }, [])

  const handleStatusChange = (quest: Quest, status: QuestStatus) => {
    if (status === quest.status) return
    setUpdatingIds((prev) => new Set(prev).add(quest.id))
    setUpdateError(null)
    updateQuestStatus(quest.id, status)
      .then((updated) => {
        setQuests((prev) =>
          prev.map((q) => (q.id === updated.id ? updated : q)),
        )
      })
      .catch((e: unknown) => {
        setUpdateError(
          e instanceof Error ? e.message : '状態の更新に失敗しました',
        )
      })
      .finally(() =>
        setUpdatingIds((prev) => {
          const next = new Set(prev)
          next.delete(quest.id)
          return next
        }),
      )
  }

  const inProgress = quests.filter((q) => q.status === 'in_progress')
  const totalPoints = inProgress.reduce((sum, q) => sum + q.points, 0)

  return (
    <div className="app">
      <header>
        <h1>fame-quest-tracker</h1>
        <p className="subtitle">
          『ファイアーエムブレム 万紫千紅』人助け・名声管理
        </p>
        {!loading && !error && (
          <p className="summary">
            進行中 {inProgress.length} 件 ・ 獲得予定 {totalPoints} pt
          </p>
        )}
      </header>
      <main>
        {loading && <p>読み込み中…</p>}
        {error && (
          <p className="error">
            {error}
            <br />
            APIサーバー（go run ./cmd/server）が起動しているか確認してください。
          </p>
        )}
        {updateError && <p className="error">{updateError}</p>}
        {!loading && !error && (
          <ul className="quest-list">
            {quests.map((q) => (
              <QuestCard
                key={q.id}
                quest={q}
                updating={updatingIds.has(q.id)}
                onStatusChange={handleStatusChange}
              />
            ))}
          </ul>
        )}
      </main>
    </div>
  )
}
