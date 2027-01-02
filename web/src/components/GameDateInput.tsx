import { useRef } from 'react'
import {
  combineGameDateInput,
  DAYS_PER_MONTH,
  isGameDateInputRepresentable,
  splitGameDateInput,
} from '../date'

interface GameDateInputProps {
  // 表示名（「期日」「ゲーム内日付」）。入力欄のラベルは
  // 「期日の月」「期日の日」のように組み立てる
  label: string
  // 保存形式 "月/日" の文字列。空文字は未入力
  value: string
  onChange: (value: string) => void
  disabled?: boolean
  invalid?: boolean
  monthPlaceholder?: string
  dayPlaceholder?: string
}

// ゲーム内日付（月/日）の入力欄。スマホの数字キーボードで
// 「/」が打ちづらいため、月・日の数値入力2つに分ける。
// 値の受け渡しは従来どおり "月/日" 文字列で、検証は呼び出し側が
// parseGameDate で行う（片方だけ入力・範囲外は不正として扱う）。
export function GameDateInput({
  label,
  value,
  onChange,
  disabled = false,
  invalid = false,
  monthPlaceholder,
  dayPlaceholder,
}: GameDateInputProps) {
  const { month, day } = splitGameDateInput(value)
  const monthRef = useRef<HTMLInputElement>(null)
  const dayRef = useRef<HTMLInputElement>(null)
  // 旧データの自由形式（「未定」など）は数値入力欄では空欄に
  // 見えてしまい、そのままでは消せない。現在の値を表示し、
  // 明示的にクリアできるようにする
  const legacy = !isGameDateInputRepresentable(value)
  // type="number" は「-」など数値として未完成の入力でも
  // value が空文字になる。そのまま結合すると両欄空欄と区別
  // できず、空欄クリアとして保存されてしまうため、
  // validity.badInput のときは不正な値として扱う。
  // 空欄に「-」を打った場合は value が変わらず React の
  // onChange が発火しないため、onInput で拾う
  const inputValue = (el: HTMLInputElement) =>
    el.validity.badInput ? '-' : el.value
  // 代替文字「-」をそのまま value に戻すとブラウザが空欄に
  // サニタイズし、空欄でBackspaceを押しても消せなくなる。
  // 表示は空欄にし、削除キーで代替文字自体をクリアする
  const displayValue = (part: string) => (part === '-' ? '' : part)
  const clearBadInputOnDelete =
    (part: string, other: string, isMonth: boolean) =>
    (e: React.KeyboardEvent<HTMLInputElement>) => {
      if (part !== '-' || (e.key !== 'Backspace' && e.key !== 'Delete')) {
        return
      }
      e.preventDefault()
      // Reactの状態だけでなく入力要素自体もクリアしないと、
      // ブラウザ内部の badInput が残ってフォーム送信が
      // 制約検証で止まってしまう
      e.currentTarget.value = ''
      onChange(
        isMonth
          ? combineGameDateInput('', other)
          : combineGameDateInput(other, ''),
      )
    }
  return (
    <span className="game-date-input">
      <span className="game-date-label">{label}</span>
      {legacy && (
        <span className="game-date-legacy">
          現在の値「{value}」
          <button
            type="button"
            className="data-button game-date-clear"
            disabled={disabled}
            aria-label={`${label}をクリア`}
            onClick={() => {
              // 状態だけでなく入力要素自体もリセットしないと、
              // ブラウザ内部の badInput が残って送信が止まる
              if (monthRef.current) monthRef.current.value = ''
              if (dayRef.current) dayRef.current.value = ''
              onChange('')
            }}
          >
            クリア
          </button>
        </span>
      )}
      <input
        ref={monthRef}
        type="number"
        inputMode="numeric"
        min={1}
        max={12}
        value={displayValue(month)}
        placeholder={monthPlaceholder}
        disabled={disabled}
        aria-label={`${label}の月`}
        aria-invalid={invalid}
        onInput={(e) =>
          onChange(combineGameDateInput(inputValue(e.currentTarget), day))
        }
        onKeyDown={clearBadInputOnDelete(month, day, true)}
      />
      月
      <input
        ref={dayRef}
        type="number"
        inputMode="numeric"
        min={1}
        max={DAYS_PER_MONTH}
        value={displayValue(day)}
        placeholder={dayPlaceholder}
        disabled={disabled}
        aria-label={`${label}の日`}
        aria-invalid={invalid}
        onInput={(e) =>
          onChange(combineGameDateInput(month, inputValue(e.currentTarget)))
        }
        onKeyDown={clearBadInputOnDelete(day, month, false)}
      />
      日
    </span>
  )
}
