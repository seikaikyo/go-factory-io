# S2F33 報表定義上限與 gRPC 寫入權杖

- **type**: fix
- **status**: completed
- **建立日期**: 2026-11-29

## 背景

2026-11-29 唯讀稽核列出兩項：

1. S2F33（Define Report）把主機送來的報表定義直接寫進 `EventManager` 的 map，沒有筆數上限。Studio 的 `SimulatorDemo` 模式讓訪客可以送自訂 SML 給內建模擬器（模擬器以 `FullAccessPolicy` 接受寫入），實測 8 KB 一則訊息可定義 225 筆報表，每則留下約 12.5 KB，只有重啟或空清單的 S2F33 才清掉。
2. `secsgem simulate` 的 gRPC 伺服器只收一把讀取權杖，`SetEquipmentConstant` 與 `ExecuteCommand` 兩個寫入 RPC 拿讀取權杖就能呼叫；REST 那邊沒有寫入權杖時寫入端點回 403，gRPC 沒有跟上。

## 變更內容

### 1. 報表定義上限

`pkg/driver/gem/event.go`、`pkg/driver/gem/handler.go`

- 新增常數 `MaxReportDefinitions = 1000`（報表總數）與 `MaxVIDsPerReport = 256`（單筆報表的 VID 數），最壞情況約 1000 × 256 × 4 位元組，約 1 MB。
- 新增 `EventManager.ApplyReportDefinitions`：在同一把鎖內算出套用後的報表總數，超過上限就整則不寫入並回錯誤；重新定義既有 RPTID 與刪除不算新增，表滿時主機仍可取代與刪除。
- `handleS2F33` 先解析整則訊息，任一筆 VID 數超過上限或總數超過上限時回 DRACK 1（SEMI E5：Denied, insufficient space），不寫入任何一筆。
- `DefineReport` 簽章與行為不變（設備端程式自己呼叫的路徑）。
- S2F35：每個 CEID 連結的 RPTID 數超過 `MaxReportDefinitions` 時回 LRACK 1（insufficient space），整則不寫入。S2F35 只更新既有事件，不會新增 map 項目，這裡防的是重複 RPTID 撐大清單。
- S2F37 只切換既有事件的啟用旗標，不新增資料，不改。

### 2. gRPC 讀寫權杖分開

`api/grpc/server.go`、`cmd/secsgem/main.go`

- 新增 `grpcapi.Auth{ReadToken, WriteToken}` 與 `grpcapi.NewServerWithAuth`，語意比照 `rest.Auth`：讀取 RPC 接受讀或寫權杖；寫入 RPC 只接受寫權杖；沒設寫權杖時寫入 RPC 一律回 `PermissionDenied`（沒設任何權杖時讀取 RPC 照舊開放，啟動時仍由 `RequireTokenForListen` 限定 loopback）。
- 權杖比對改用 `security.CompareToken`（`crypto/subtle.ConstantTimeCompare`）。
- `NewServer(session, handler, logger, token)` 簽章不變，等同 `Auth{ReadToken: token, WriteToken: token}`；token 為空時維持原本全開的行為，外部使用者不受影響。
- `secsgem simulate` 改用 `NewServerWithAuth` 傳入讀、寫兩把權杖；沒有寫入權杖時的啟動警告補上 gRPC 寫入 RPC。

## 影響範圍

| 對象 | 影響 |
| --- | --- |
| 函式庫使用者 | 只新增 API；`NewServer`、`DefineReport` 簽章與行為不變。dashai-go 只用 `pkg/studio` |
| 主機端 | 單台設備超過 1000 筆報表或單筆超過 256 個 VID 的 S2F33 會收到 DRACK 1 |
| `secsgem simulate` | 沒有寫入權杖時 gRPC 寫入 RPC 回 `PermissionDenied`；只有讀取權杖的呼叫端不能再改 EC 或下指令 |

## UI 規格

無 UI。

## 測試計畫

1. `pkg/driver/gem`：S2F33 超過總數上限、單筆 VID 超過上限時回 DRACK 1 且報表數不變；表滿時取代、刪除、空清單 S2F33 仍可用；S2F35 超過上限回 LRACK 1。
2. `api/grpc`：用 bufconn 起 gRPC，讀權杖打寫入 RPC 得 `PermissionDenied`、寫權杖成功、讀取 RPC 兩把都成功；沒設寫權杖時寫入 RPC 得 `PermissionDenied`；`NewServer("")` 維持全開。
3. 新測試先在舊邏輯上跑一次確認失敗，再改實作。
4. `go build ./...`、`go vet ./...`、`go test ./...`、`govulncheck ./...` 全過（GOTOOLCHAIN=go1.26.11）。
