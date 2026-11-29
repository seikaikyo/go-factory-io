# 單一事件展開值上限、Studio 主動訊息讀取、gRPC JSON 編解碼器

- **type**: fix
- **status**: in-progress
- **建立日期**: 2026-11-29

## 背景

2026-11-29 本機實測找到兩項：

1. Studio 示範模式（`SimulatorDemo`，訪客可以驅動內建模擬器）下，主機先用 S2F33 定義 1 份 256 個 VID 的報表，再用 S2F35 把 CEID 100 連到這份報表 1000 次、S2F37 啟用事件，設定全部被接受。之後每次事件的 S6F11 帶 256,000 個值。Studio 沒有任何地方讀主機端的主動訊息（`simulator.Host.ReceiveMessage` 沒有呼叫端），這些 S6F11 堆在 HSMS session 256 格的收件佇列裡不被取走。實測 5 分鐘 RSS 從 64 MB 漲到 100 MB，對照組不變。
2. 出貨的執行檔沒有註冊 gRPC codec。`api/grpc/types.go` 的訊息是一般 Go 結構，不是 `proto.Message`，任何 unary RPC 都在解碼時失敗（`Internal: want proto.Message`）。既有測試靠測試檔裡自己註冊的 JSON codec 才通過。

## 變更內容

### 1. 單一事件展開值上限

`pkg/driver/gem/event.go`、`pkg/driver/gem/handler.go`

- 新增常數 `MaxEventReportValues = 4096`：一個事件連到的所有報表 VID 數加總的上限，等於 16 份滿 256 個 VID 的報表。
- 新增 `EventManager.ApplyEventLinks`：同一把鎖內先驗後寫。每個連結的 RPTID 先去重（保留第一次出現的順序）；未知 CEID 或 RPTID 的連結照舊略過；任一連結展開後超過上限就整則不連結並回 `ErrEventSpace`。
- `handleS2F35` 改成先解析整則再呼叫 `ApplyEventLinks`，超過上限回 LRACK 1（insufficient space）。既有「單一連結 RPTID 超過 1000 回 LRACK 1」的預檢保留。
- `ApplyReportDefinitions`（S2F33）同步檢查：重新定義報表會讓已連結的事件超過上限、且比原本更大時，整則不寫入並回 `ErrReportSpace`（handler 回 DRACK 1）。沒有這條，先連 17 份各 1 個 VID 的報表、再用 S2F33 把它們改成各 256 個 VID，就能繞過 S2F35 的檢查。刪除與縮小報表一律放行。
- `LinkEventReport`、`DefineReport` 簽章與行為不變（設備端程式自己呼叫的路徑）。

### 2. Studio 讀掉主機端的主動訊息

`pkg/studio/server.go`

- `ConnectHost` 成功後起一個 goroutine，持續呼叫 `host.ReceiveMessage` 讀掉主動訊息後丟棄。
- goroutine 在三種情況結束：`ConnectHost` 傳入的 ctx 結束、主機 session 關閉（`Session.Done()`）、`StopAll`。`StopAll` 等它結束才關主機。
- 不改 `hsms.Session` 的佇列行為，其他使用者不受影響。讀到的訊息不回 S6F12，也不進 trace，維持原本畫面內容。

### 3. gRPC JSON 編解碼器

`api/grpc/codec.go`、`README.md`

- 把 JSON codec 從測試檔搬到 `api/grpc` 套件，在 `init` 以 `encoding.RegisterCodec` 註冊，名稱 `json`。伺服器收到 `application/grpc+json` 的請求就能解碼。
- 不用 `grpc.ForceServerCodec`：它在 grpc-go 標為實驗性，而且會把依 .proto 產生的用戶端送來的 protobuf 當 JSON 解。
- README 寫明用戶端要送 `application/grpc+json`（Go 用 `grpc.CallContentSubtype("json")`），依 .proto 產生、用預設 protobuf 編碼的用戶端不支援。

## 影響範圍

| 對象 | 影響 |
| --- | --- |
| 主機端 | S2F35 單一事件展開超過 4096 個值回 LRACK 1；S2F33 讓已連結事件超過 4096 個值回 DRACK 1；重複 RPTID 會被合併 |
| 函式庫使用者 | 只新增 `ApplyEventLinks`、`EventLink`、`ErrEventSpace`、`MaxEventReportValues`；既有簽章不變 |
| dashai-go（只用 `pkg/studio`） | 主動訊息不再堆在記憶體；不需改程式 |
| gRPC 用戶端 | 帶 json content-subtype 的呼叫可用；匯入 `api/grpc` 的行程會註冊名為 `json` 的 codec |

## UI 規格

無 UI。

## 測試計畫

1. `pkg/driver/gem`：S2F35 把同一份 256 VID 報表連 1000 次後只留 1 筆、事件展開 257 個值；17 份滿報表回 LRACK 1 且同一則訊息裡其他連結也不寫入，16 份回 LRACK 0；先連小報表再用 S2F33 放大超過上限回 DRACK 1 且報表不變，放大到上限內與刪除回 DRACK 0。
2. `pkg/studio`：模擬器送 5 次 S6F11 後，主機佇列在短時間內是空的；`StopAll` 與主機 session 自行關閉兩種情況下讀取 goroutine 都會結束。
3. `api/grpc`：用戶端用未註冊的 JSON codec（只靠伺服器套件註冊的 codec）呼叫 GetStatus 成功；測試檔不再自己註冊 codec，既有測試照樣通過。
4. 新測試先在舊程式上跑一次確認失敗，再改實作。
5. `go build ./...`、`go vet ./...`、`go test ./...`、改到的套件 `go test -race`、`govulncheck ./...` 全過（GOTOOLCHAIN=go1.26.11）。
