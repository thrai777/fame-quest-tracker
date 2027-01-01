import { deadlineLabel, deadlineLevel } from '../date'
import type { Quest, QuestStatus } from '../types'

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
  // 期日までの残り日数。期日なし・完了/失敗・現在日付未設定なら null
  daysRemaining: number | null
  onStatusChange: (quest: Quest, status: QuestStatus) => void
  onDeliveryChange: (quest: Quest, delta: number) => void
  onEditClick: (quest: Quest) => void
  onDeleteClick: (quest: Quest) => void
  // 編集中のときだけ編集フォームが入る
  children?: React.ReactNode
}

export function QuestCard({
  quest,
  updating,
  daysRemaining,
  onStatusChange,
  onDeliveryChange,
  onEditClick,
  onDeleteClick,
  children,
}: QuestCardProps) {
  const cardClass =
    daysRemaining !== null && deadlineLevel(daysRemaining) !== 'ok'
      ? `quest-card quest-card-${deadlineLevel(daysRemaining)}`
      : 'quest-card'
  return (
    <li className={cardClass}>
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
        {daysRemaining !== null && (
          <span
            className={`deadline-badge deadline-${deadlineLevel(daysRemaining)}`}
          >
            {deadlineLabel(daysRemaining)}
          </span>
        )}
      </div>
      {quest.note && <div className="quest-note">{quest.note}</div>}
      <DeliveryProgress
        quest={quest}
        updating={updating}
        onDeliveryChange={onDeliveryChange}
      />
      <div className="quest-actions">
        <button
          type="button"
          className="data-button"
          aria-label={`${quest.name}を編集`}
          disabled={updating}
          onClick={() => onEditClick(quest)}
        >
          編集
        </button>
        <button
          type="button"
          className="data-button danger-button"
          aria-label={`${quest.name}を削除`}
          disabled={updating}
          onClick={() => onDeleteClick(quest)}
        >
          削除
        </button>
      </div>
      {children}
    </li>
  )
}
