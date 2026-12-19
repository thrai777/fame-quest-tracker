import { useEffect, useRef, useState } from 'react'
import './App.css'
import {
  fetchFameTotal,
  fetchQuests,
  importState,
  updateFameTotal,
  updateQuestCollectedDelta,
  updateQuestStatus,
} from './api'
import { fameProgress, pointsToLevel } from './fame'
import type { Quest, QuestStatus } from './types'

const STATUS_LABEL: Record<QuestStatus, string> = {
  not_accepted: '未受注',
  in_progress: '進行中',
  completed: '完了',
  failed: '失敗',
}

const STATUS_OPTIONS = Object.keys(STATUS_LABEL) as QuestStatus[]

interface DeliveryProgressProps {
  quest: Quest
  updating: boolean
  onDeliveryChange: (quest: Quest, delta: number) => void
}

function DeliveryProgress({
  quest,
  updating,
  onDeliveryChange,
}: DeliveryProgressProps) {
  const d = quest.delivery
  if (!d) return null
  const remaining = Math.max(d.required - d.collected, 0)
  const percent = Math.min(100, Math.round((d.collected / d.required) * 100))
  return (
    <div className="delivery">
      <div className="delivery-text">
        <span>
          {d.item} {d.collected}/{d.required}
          {remaining > 0 ? `（あと ${remaining}）` : '（納品可能）'}
        </span>
        <span className="delivery-controls">
          <button
            type="button"
            aria-label={`${quest.name}：${d.item}を1つ減らす`}
            disabled={updating || d.collected <= 0}
            onClick={() => onDeliveryChange(quest, -1)}
          >
            −
          </button>
          <button
            type="button"
            aria-label={`${quest.name}：${d.item}を1つ増やす`}
            disabled={updating || d.collected >= d.required}
            onClick={() => onDeliveryChange(quest, 1)}
          >
            ＋
          </button>
        </span>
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
  onDeliveryChange: (quest: Quest, delta: number) => void
}

function QuestCard({
  quest,
  updating,
  onStatusChange,
  onDeliveryChange,
}: QuestCardProps) {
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
      <DeliveryProgress
        quest={quest}
        updating={updating}
        onDeliveryChange={onDeliveryChange}
      />
    </li>
  )
}

export default function App() {
  const [quests, setQuests] = useState<Quest[]>([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [updatingIds, setUpdatingIds] = useState<Set<string>>(() => new Set())
  const [updateError, setUpdateError] = useState<string | null>(null)
  const [fameTotal, setFameTotal] = useState(4870)
  const [fameLoaded, setFameLoaded] = useState(false)
  const [dataMessage, setDataMessage] = useState<string | null>(null)
  const importInputRef = useRef<HTMLInputElement>(null)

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
    fetchFameTotal()
      .then((total) => {
        setFameTotal(total)
        setFameLoaded(true)
      })
      .catch(() => {
        // 取得できない場合は初期値のまま表示し、保存もしない
      })
    return () => controller.abort()
  }, [])

  // 名声合計の変更を少し待ってから保存する（入力途中の連打対策）。
  // サーバーから読み込む前は保存しない（初期値で上書きしないため）。
  useEffect(() => {
    if (!fameLoaded) return
    const timer = setTimeout(() => {
      updateFameTotal(fameTotal).catch((e: unknown) => {
        setUpdateError(
          e instanceof Error ? e.message : '名声合計の保存に失敗しました',
        )
      })
    }, 600)
    return () => clearTimeout(timer)
  }, [fameTotal, fameLoaded])

  const applyUpdate = (quest: Quest, request: Promise<Quest>) => {
    setUpdatingIds((prev) => new Set(prev).add(quest.id))
    setUpdateError(null)
    request
      .then((updated) => {
        setQuests((prev) =>
          prev.map((q) => (q.id === updated.id ? updated : q)),
        )
      })
      .catch((e: unknown) => {
        setUpdateError(
          e instanceof Error ? e.message : 'クエストの更新に失敗しました',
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

  const handleStatusChange = (quest: Quest, status: QuestStatus) => {
    if (status === quest.status) return
    applyUpdate(quest, updateQuestStatus(quest.id, status))
  }

  const handleDeliveryChange = (quest: Quest, delta: number) => {
    applyUpdate(quest, updateQuestCollectedDelta(quest.id, delta))
  }

  const handleImportFile = async (file: File) => {
    if (
      !window.confirm(
        '現在のデータをインポート内容で置き換えます。よろしいですか？',
      )
    ) {
      return
    }
    setDataMessage(null)
    setUpdateError(null)
    try {
      await importState(await file.text())
      const [data, total] = await Promise.all([fetchQuests(), fetchFameTotal()])
      setQuests(data)
      setFameTotal(total)
      setFameLoaded(true)
      setDataMessage('インポートしました')
    } catch (e: unknown) {
      setUpdateError(
        e instanceof Error ? e.message : 'インポートに失敗しました',
      )
    }
  }

  const inProgress = quests.filter((q) => q.status === 'in_progress')
  const totalPoints = inProgress.reduce((sum, q) => sum + q.points, 0)

  const fame = fameProgress(fameTotal)
  const toLevel8 = pointsToLevel(fameTotal, 8)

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
        <div className="fame">
          <label className="fame-input">
            名声合計
            <input
              type="number"
              min={0}
              step={10}
              value={fameTotal}
              onChange={(e) => setFameTotal(Number(e.target.value) || 0)}
            />
            pt
          </label>
          <span className="fame-level">名声 Lv{fame.level}</span>
          {fame.level < 12 ? (
            <span>
              Lv{fame.level + 1}まであと {fame.toNextLevel} pt
            </span>
          ) : (
            <span>上限到達</span>
          )}
          {toLevel8 > 0 && <span>Lv8まであと {toLevel8} pt</span>}
        </div>
        <div className="data-controls">
          <a className="data-button" href="/api/export" download>
            エクスポート
          </a>
          <button
            type="button"
            className="data-button"
            onClick={() => importInputRef.current?.click()}
          >
            インポート
          </button>
          <input
            ref={importInputRef}
            type="file"
            accept="application/json,.json"
            hidden
            onChange={(e) => {
              const file = e.target.files?.[0]
              e.target.value = ''
              if (file) void handleImportFile(file)
            }}
          />
          {dataMessage && <span className="data-message">{dataMessage}</span>}
        </div>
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
                onDeliveryChange={handleDeliveryChange}
              />
            ))}
          </ul>
        )}
      </main>
    </div>
  )
}
