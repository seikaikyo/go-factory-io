import { createHmac, randomUUID } from "node:crypto";
import type { IncomingMessage } from "node:http";
import { neon } from "@neondatabase/serverless";

/* 前端金絲雀。值在 Vercel 環境變數 SCANNER_CANARY，不寫進原始碼：寫死等於公開的告警按鈕。
   誘餌 /.env 把它放進 API_KEY，有人撿走拿來打代理時，比對命中就寫紀錄並告警。
   檔名底線開頭，Vercel 不會把它當成端點。 */

const SITE = "studio";
// Sentry DSN 是公開值，index.html 的前端設定已經寫明；這個站沒有伺服器端的 DSN 環境變數
export const STUDIO_SENTRY_DSN = "https://f20f38aa717c78d4354aaa31ddc35fc0@o4511162203766784.ingest.us.sentry.io/4512056327405568";
const CANARY_HEADERS = ["authorization", "x-api-key", "x-origin-key"] as const;

/** 讀金絲雀。太短或跟真的 ORIGIN_KEY 一樣就當成沒設，誘餌絕不能外露真金鑰。 */
export function readCanary(raw: string | undefined, realKey: string): string {
  const value = (raw ?? "").trim();
  if (value.length < 32) return "";
  if (realKey && value === realKey.trim()) return "";
  return value;
}

/** 誘餌內容。沒有金絲雀就不給 API_KEY 那一行，不放預設值。 */
export function decoyEnv(canary: string, apiBase: string): string {
  const lines = ["APP_ENV=production", "LOG_LEVEL=info", `API_BASE_URL=${apiBase}`];
  if (canary) lines.push(`API_KEY=${canary}`);
  return `${lines.join("\n")}\n`;
}

/** 金絲雀出現在哪個管道，沒出現回空字串。 */
export function canaryChannel(canary: string, headers: Record<string, string | undefined>, search: string): string {
  if (!canary) return "";
  for (const name of CANARY_HEADERS) {
    if ((headers[name] ?? "").includes(canary)) return name;
  }
  return search.includes(canary) ? "query" : "";
}

/** Node 的標頭值可能是陣列，攤平成字串方便比對。 */
export function flatHeaders(req: IncomingMessage): Record<string, string | undefined> {
  const out: Record<string, string | undefined> = {};
  for (const [k, v] of Object.entries(req.headers)) out[k] = Array.isArray(v) ? v.join(", ") : v;
  return out;
}

export interface CanaryEvent {
  kind: "decoy" | "canary" | "follow";
  channel: string;
  ip: string;
  chain: string;
  method: string;
  path: string;
  ua: string;
  /** 雜湊編號（_canary-follow.ts），follow 一定要有 */
  actor?: string;
  /** 國家兩碼（Vercel 的 x-vercel-ip-country），攻擊路線頁顯示國旗用 */
  country?: string;
  /** 請求標頭（flatHeaders 的結果），只取白名單 */
  headers?: Record<string, string | undefined>;
}

// 紀錄附帶的請求資訊（白名單，帶憑證的標頭不收），值先遮掉金絲雀再截長度。
const EXTRA_HEADERS: Record<string, string> = {
  accept: "accept",
  "accept-language": "accept_language",
  "accept-encoding": "accept_encoding",
  "sec-fetch-site": "sec_fetch_site",
  "sec-fetch-mode": "sec_fetch_mode",
  "sec-fetch-dest": "sec_fetch_dest",
  "sec-ch-ua": "sec_ch_ua",
  "sec-ch-ua-platform": "sec_ch_ua_platform",
  "sec-ch-ua-mobile": "sec_ch_ua_mobile",
  "upgrade-insecure-requests": "upgrade_insecure_requests",
  referer: "referer",
  "signature-agent": "signature_agent",
  "x-vercel-ip-country-region": "region",
  "x-vercel-ip-timezone": "timezone",
};
// 站台在部署設定裡加的回應安全標頭，平台也會帶進函式收到的請求標頭，一併拿掉
const PLATFORM_HEADER =
  /^(x-vercel-|x-forwarded-|x-middleware-|x-invoke-|x-invocation-id$|x-real-ip$|forwarded$|x-matched-path$|content-security-policy$|permissions-policy$|referrer-policy$|x-content-type-options$|x-frame-options$|strict-transport-security$|x-xss-protection$|cross-origin-|date$)/;
const EXTRA_MAX = 120;

function canaryExtra(h: Record<string, string | undefined>, mask: (v: string) => string): Record<string, string> {
  const out: Record<string, string> = {};
  for (const [name, key] of Object.entries(EXTRA_HEADERS)) {
    const v = h[name];
    if (v) out[key] = mask(v).slice(0, EXTRA_MAX);
  }
  const city = h["x-vercel-ip-city"];
  if (city) {
    let decoded = city;
    try {
      decoded = decodeURIComponent(city);
    } catch {
      // 編碼壞掉就存原樣
    }
    out.city = decoded.slice(0, EXTRA_MAX);
  }
  const names = Object.keys(h).filter((n) => !PLATFORM_HEADER.test(n));
  if (names.length > 0) out.header_names = mask(names.join(",")).slice(0, 300);
  return out;
}

// 紀錄寫進 redteam 資料庫的 canary.events。CANARY_DB_URL 只能呼叫 canary.record()，
// 外洩了最多多寫幾列。資料庫閒置會暫停，第一筆要等它醒來，所以給 8 秒。
// 每個執行個體每分鐘最多送 60 次，免得有人連送把資料庫一直叫醒、吃光免費方案的運算時數。
const RECORD_TIMEOUT_MS = 8000;
const MAX_PER_MINUTE = 60;
let sql: ReturnType<typeof neon> | null = null;
let windowStart = 0;
let sentInWindow = 0;

/** 寫一列紀錄。失敗不影響回應，也不記錯誤內容（連線字串可能出現在錯誤訊息裡）；查詢字串只有 follow 存。 */
export async function recordCanaryEvent(e: CanaryEvent, canary: string): Promise<void> {
  const url = (process.env.CANARY_DB_URL ?? "").trim();
  if (!url) return;
  const now = Date.now();
  if (now - windowStart >= 60_000) {
    windowStart = now;
    sentInWindow = 0;
  }
  if (sentInWindow >= MAX_PER_MINUTE) return;
  sentInWindow += 1;
  sql ??= neon(url);
  // 金絲雀的值不進紀錄，對方把它塞在識別字串或路徑裡也一樣
  const mask = (s: string) => (canary ? s.split(canary).join("[canary]") : s);
  const ua = mask(e.ua);
  try {
    await sql.query(
      "select canary.record($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11::jsonb)",
      [
        SITE, e.kind, e.channel, e.ip, e.chain, e.method, mask(e.path), ua, e.actor ?? "",
        (e.country ?? "").toUpperCase(),
        JSON.stringify(e.headers ? canaryExtra(e.headers, mask) : {}),
      ],
      { fetchOptions: { signal: AbortSignal.timeout(RECORD_TIMEOUT_MS) } },
    );
  } catch {
    // 吞掉
    return;
  }
  if (e.kind !== "follow") await inBackground(notifyBite(e.ua));
}

type Background = { waitUntil?: (p: Promise<unknown>) => void };

/** 通知放到回應之後跑（Vercel 的 waitUntil），不讓誘餌回應等它；本機沒有就直接等 */
async function inBackground(p: Promise<void>): Promise<void> {
  const ctx = (globalThis as Record<symbol, { get?: () => Background | undefined } | undefined>)[
    Symbol.for("@vercel/request-context")
  ]?.get?.();
  if (ctx?.waitUntil) ctx.waitUntil(p);
  else await p;
}


// 真的咬餌時通知戰情頁。只送站名與時間並簽章；要不要處理由戰情頁決定。演練與自我檢測不送。失敗吞掉。
const BITE_ENDPOINT = "https://sec.seikai.dev/api/internal/canary-bite";
// 有人連續掃誘餌時不要每一筆都通知
const NOTIFY_GAP_MS = 10_000;
let lastNotify = 0;

async function notifyBite(ua: string): Promise<void> {
  const key = (process.env.CANARY_ACTOR_KEY ?? "").trim();
  if (!key || ua.startsWith("owner-canary-trip-test") || ua === "trace-demo-security-self-check") return;
  const ts = Date.now();
  if (ts - lastNotify < NOTIFY_GAP_MS) return;
  lastNotify = ts;
  const sig = createHmac("sha256", key).update(`bite\n${SITE}\n${ts}`).digest("hex");
  try {
    await fetch(BITE_ENDPOINT, {
      method: "POST",
      headers: { "Content-Type": "application/json", "X-Canary-Sig": sig },
      body: JSON.stringify({ site: SITE, ts }),
      signal: AbortSignal.timeout(5000),
    });
  } catch {
    // 通知失敗只少一次雲端分析，紀錄已經寫進去了
  }
}

// 告警：函式端沒有 Sentry SDK，直接用 envelope 端點送一則事件。
// 每個執行個體 15 分鐘最多一則，否則知道值的人能靠連送把信箱灌爆。
const ALERT_INTERVAL_MS = 15 * 60 * 1000;
let lastAlertAt = 0;

/** 送金絲雀告警。訊息跟其他站一致，每日巡檢靠這個字串認金絲雀告警。 */
export async function sendCanaryAlert(dsn: string, tags: { via: string; path: string; ip: string }, extra: { method: string; ua: string }): Promise<void> {
  const now = Date.now();
  if (now - lastAlertAt < ALERT_INTERVAL_MS) return;
  lastAlertAt = now;
  try {
    // DSN 格式 https://<公開金鑰>@<主機>/<路徑前綴>/<專案編號>
    const d = new URL(dsn);
    const segs = d.pathname.split("/").filter(Boolean);
    const projectId = segs.pop();
    if (!d.username || !projectId) return;
    const endpoint = `${d.protocol}//${d.host}${segs.length ? `/${segs.join("/")}` : ""}/api/${projectId}/envelope/`;
    const eventId = randomUUID().replace(/-/g, "");
    const cut = (s: string) => s.slice(0, 199);
    const payload = JSON.stringify({
      event_id: eventId,
      timestamp: now / 1000,
      platform: "node",
      level: "error",
      environment: "production",
      message: "scanner_watch canary-used",
      tags: { canary: SITE, via: cut(tags.via), path: cut(tags.path), ip: cut(tags.ip) },
      extra: { method: extra.method, ua: extra.ua.slice(0, 200) },
    });
    const body = [
      JSON.stringify({ event_id: eventId, sent_at: new Date(now).toISOString(), dsn }),
      JSON.stringify({ type: "event", length: Buffer.byteLength(payload), content_type: "application/json" }),
      payload,
    ].join("\n") + "\n";
    await fetch(endpoint, {
      method: "POST",
      headers: {
        "content-type": "application/x-sentry-envelope",
        "x-sentry-auth": `Sentry sentry_version=7, sentry_key=${d.username}, sentry_client=${SITE}-canary/1.0`,
      },
      body,
      signal: AbortSignal.timeout(2000),
    });
  } catch {
    // 告警失敗不影響回應
  }
}
