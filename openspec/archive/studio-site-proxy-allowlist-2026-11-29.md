# studio-site 後端代理只轉 factory 前綴

- **type**: fix
- **status**: completed
- **建立日期**: 2026-11-29

## 背景

`studio-site/api/backend/index.ts` 是 Vercel 函式，把同源的 `/api/backend/<alias>/<path>` 帶上伺服器端的 `ORIGIN_KEY` 轉給後端。它只檢查 alias 有沒有對應的後端網址，沒有檢查路徑。用本機測試工具直接呼叫函式（假後端記錄收到的請求）：

- `?alias=api&path=secret/admin` 會帶著金鑰轉到後端的 `/secret/admin`
- `path=factory/../../admin` 經 `new URL()` 正規化成 `/admin`，一樣帶金鑰
- `alias=__proto__`、`constructor`、`toString` 從原型鏈取到值，`new URL()` 丟 Invalid URL，函式回 500

同一支代理在 smart-factory-demo 已經補過這些檢查，studio-site 沒有跟上。

## 變更內容

`studio-site/api/backend/index.ts` 改成跟 smart-factory-demo 的代理相同：

- alias 與路徑前綴白名單 `{ api: ["factory"] }`。`studio.js` 的 `API_BASE` 是 `/api/backend/api/factory/api/v1/equipment/studio`，`chat.js` 走同一個 `API_BASE`，沒有其他呼叫。
- alias 查表改用 `Object.hasOwn`。
- 路徑出現 `.`、`..` 段、反斜線、`%2F`、`%5C` 時回 400。
- 保留結尾斜線。

## 影響範圍

| 對象 | 影響 |
| --- | --- |
| studio.seikai.dev 的 `/api/backend/api/factory/...` | 照常轉送 |
| 其他 alias 或路徑 | 回 404 或 400，不再帶金鑰轉出 |
| 函式以外的部分 | 無 |

## UI 規格

無 UI 變更。

## 測試計畫

1. 本機測試工具對改前、改後各跑一次：改前上述三類請求被轉出或回 500；改後回 404 或 400，`factory/ping` 與 POST 照常轉送。
2. 推送後確認 Vercel 的 studio-site 正式部署 READY，打開 studio.seikai.dev 確認頁面與 studio 資料照常載入。
