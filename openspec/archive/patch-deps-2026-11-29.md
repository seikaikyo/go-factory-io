# 修補 gorilla/websocket 與 golang.org/x/net 相依漏洞

- **type**: fix
- **status**: completed
- **建立日期**: 2026-11-29

## 背景

2026-11-29 osv-scanner 掃到 go.mod 有 3 筆已有修補版的漏洞：github.com/gorilla/websocket 1.5.3（GO-2026-6278，只有未發版提交 d67f418 修好），golang.org/x/net 0.60.0（2 筆，0.62.0 修好）。兩者都是間接相依，websocket 由 eclipse/paho.mqtt.golang 引入（pkg/bridge/mqtt）。

## 變更內容

- gorilla/websocket 1.5.3 → v1.5.4-0.20240701034025-d67f41855da4
- golang.org/x/net 0.60.0 → 0.63.0，連帶 x/sync 0.25.0、x/sys 0.50.0、x/text 0.44.0

## 影響範圍

| 對象 | 影響 |
| --- | --- |
| 函式庫使用者 | dashai-go、go-edge-gateway 依賴本模組；API 不變 |
| studio-site | Vercel 靜態頁，跟著 push 重新部署，內容不變 |
| 依賴檔 | go.mod、go.sum |

## UI 規格

無 UI 變更。

## 測試計畫

1. `go build ./...`、`go vet ./...` 通過。
2. `go test ./...` 15 個套件全部通過（含 test/integration）。
3. osv-scanner 從 3 筆已有修補版降到 0 筆。
4. 推送後確認 Vercel studio-site 正式部署 READY。
