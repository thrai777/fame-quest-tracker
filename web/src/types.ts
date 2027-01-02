// api/openapi.yaml から生成した型（src/api/schema.ts）のエイリアス。
// スキーマを変えるときは api/openapi.yaml を直し、リポジトリ直下で
// `mise run generate:api` を実行して生成物を更新する。

import type {
  Delivery as GeneratedDelivery,
  Quest as GeneratedQuest,
  QuestStatus as GeneratedQuestStatus,
} from './api/schema'

export type QuestStatus = GeneratedQuestStatus

export type Delivery = GeneratedDelivery

export type Quest = GeneratedQuest
