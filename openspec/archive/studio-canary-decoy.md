---
title: 在 /.env 放金絲雀誘餌並寫進紀錄表
type: feat
status: completed
---

## 背景

- 掃描器常抓 /.env 找金鑰。這裡回一份假設定檔，API_KEY 放金絲雀（Vercel 環境變數 SCANNER_CANARY），有人撿走拿來打代理就留紀錄並告警。
- 行為比照同日上線的 smart-factory-demo 實作（api/_canary.ts、api/decoy-env.ts、api/backend/index.ts）。

## 變更內容

- api/_canary.ts：讀金絲雀（短於 32 字元或等於 ORIGIN_KEY 當成沒設）、誘餌內容、比對三個標頭與查詢字串、寫紀錄（canary.record() 參數化呼叫，每執行個體每分鐘最多 60 次、8 秒逾時、失敗吞掉、金絲雀換成 [canary]、不存查詢字串）、用 Sentry envelope 端點送告警（每執行個體 15 分鐘最多一則、2 秒逾時）。
- api/decoy-env.ts 與 vercel.json rewrite：/.env 改寫到誘餌端點。
- api/backend/index.ts：所有檢查之前比對金絲雀，命中就寫紀錄與告警，之後照原本流程。
- 新增 studio-site/package.json（type module，只有 @neondatabase/serverless 1.2.2 精確版本）與鎖檔。專案沒有建置指令，Vercel 照舊直接送出靜態檔，只多一步安裝套件。

## 影響範圍

- 只動 studio-site 的 Vercel 函式、vercel.json 與新增的 package.json，靜態頁面不變。
- 代理既有的別名白名單、路徑檢查、方法限制、轉送標頭邏輯不變。
- 告警 DSN 用 index.html 前端設定裡同一個公開 DSN，寫成常數（這個站沒有伺服器端 DSN 變數）。

## UI 規格

- 無畫面變更。

## 測試計畫

- api/ 以 tsc nodenext 檢查新增程式碼無錯誤（轉送 Buffer body 的既有型別錯誤不變）。
- 本機把函式編譯後直接呼叫，假 fetch 攔下資料庫、Sentry、後端請求：/.env 有金絲雀時含 API_KEY、沒設或等於真金鑰時沒有；代理帶 x-api-key、authorization、查詢字串時各自命中並照常轉送或照常回 404、405；第二次命中不再告警；envelope 標頭、item 長度、X-Sentry-Auth 格式正確，內容不含金絲雀。
- 上線後正式站打一次 /.env 與一次帶金絲雀的代理請求，確認紀錄表兩筆、Sentry 收到並結案。
