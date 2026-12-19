---
title: studio 金絲雀看全部路徑、代理只轉前端用到的路徑
type: security
status: in-progress
date: 2026-12-19
---

## 變更內容

- `studio-site/middleware.ts`：金絲雀出現在任何路徑都記錄與告警。轉送路徑（/api/backend）照舊由函式處理；其他路徑由 middleware 自己寫紀錄、送告警，然後照常放行。
- `studio-site/api/backend/index.ts`：只轉前端實際呼叫的五個路徑（state、trace、report 用 GET 或 HEAD，send、reset 用 POST），方法只收 GET、HEAD、POST。其他路徑回 404，方法不符回 405。

## 影響範圍

前端行為不變。帶金絲雀的一般頁面請求多寫一筆紀錄。

## UI 規格

無畫面變更。

## 測試計畫

- 本機以腳本呼叫 middleware：一般頁面放行不告警；頁面帶金絲雀（標頭或查詢字串）放行並告警；轉送路徑帶金絲雀交給函式。
- 本機以腳本呼叫代理：五個路徑照方法轉送，錯誤方法 405，其他路徑 404。
- 上線後演練：帶金絲雀打首頁，紀錄表有 canary 一筆、Sentry 有告警；頁面的 state、send 正常。
