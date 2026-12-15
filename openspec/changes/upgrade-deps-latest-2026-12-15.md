---
title: 相依套件升到最新版，不等 7 天（2026-12-15 第二輪）
type: chore
status: in-progress
---

## 變更內容

- 使用者 2026-12-15 指示「全部先升」：這一輪不套用 7 天等待，直接升到目前已發布的最新版。
- 這次升級的套件：golang.org/x/net 0.65.0（修 GO-2026-7051、GO-2026-7052）、golang.org/x/text 0.45.0、grpc 1.86.0、genproto rpc 20261214、gopcua/opcua 0.9.5；toolchain go1.26.11 改為 go1.26.12
- 每個有變動的套件都查過，沒有被撤回或標示棄用的版本。

## 影響範圍

- 鎖檔與版本宣告（Go 的 repo 動 go.mod、go.sum）。
- 不改業務邏輯、介面文字、資料結構與 API 回傳格式。

## UI 規格

- 畫面不應有任何變化。

## 測試計畫

- go build、go vet、go test 皆通過（16 個套件）
- 推送後查部署狀態、正式站一次請求與 Sentry。
