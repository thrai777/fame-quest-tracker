// api/openapi.yaml から生成した型（src/api/schema.d.ts）のエイリアス。
// スキーマを変えるときは api/openapi.yaml を直し、web/ で
// `npm run generate:api` を実行して生成物を更新する。

import type { components } from './api/schema'

export type QuestStatus = components['schemas']['QuestStatus']

export type Delivery = components['schemas']['Delivery']

export type Quest = components['schemas']['Quest']
