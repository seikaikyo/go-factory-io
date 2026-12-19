import type { IncomingMessage, ServerResponse } from "node:http";
import { canaryChannel, flatHeaders, readCanary, recordCanaryEvent, sendCanaryAlert, STUDIO_SENTRY_DSN } from "../_canary.js";
import { biteFromNode } from "../_canary-follow.js";

/* 後端只收代理流量。瀏覽器打同源 /api/backend/<alias>/<path>，
   vercel.json 的 rewrite 把它改寫成 /api/backend?alias=&path= 進到這裡
   （Vercel 函式的動態段只吃單一路徑段，所以不用 [...path] 檔名），
   這裡帶 X-Origin-Key 轉給 Render。alias 對照表在 BACKEND_ORIGINS
   （alias=origin 逗號分隔），金鑰在 ORIGIN_KEY，兩個都是伺服器端變數。
   回應用串流轉送，chat 的 SSE 才不會被整包緩衝。 */
const ORIGINS: Record<string, string> = Object.fromEntries(
  (process.env.BACKEND_ORIGINS ?? "")
    .split(",")
    .map((s) => s.trim())
    .filter(Boolean)
    .map((s) => {
      const i = s.indexOf("=");
      return [s.slice(0, i), s.slice(i + 1).replace(/\/$/, "")];
    }),
);

// 只轉這個前端實際呼叫的 alias 與路徑前綴（路徑第一段）：studio.js 的 API_BASE 是
// /api/backend/api/factory/api/v1/equipment/studio，chat.js 也走同一個 API_BASE。
// 2026-11-29 紅軍實測：少了這份白名單與下面的路徑檢查時，?alias=api&path=任意路徑
// 會帶著 ORIGIN_KEY 打到後端任何路徑（smart-factory-demo 同一支代理早已補上）
const ALLOWED_PREFIXES: Record<string, readonly string[]> = { api: ["factory"] };

// 只轉前端用得到的方法，其他一律在轉送前回 405
const ALLOWED_METHODS = ["GET", "HEAD", "POST"];

// 前端實際呼叫的完整路徑與方法（studio.js、chat.js 的 apiGet、apiPost），其餘回 404
const STUDIO = "factory/api/v1/equipment/studio";
const ALLOWED_PATHS: Record<string, readonly string[]> = {
  [`${STUDIO}/state`]: ["GET", "HEAD"],
  [`${STUDIO}/trace`]: ["GET", "HEAD"],
  [`${STUDIO}/report`]: ["GET", "HEAD"],
  [`${STUDIO}/send`]: ["POST"],
  [`${STUDIO}/reset`]: ["POST"],
};

// 不轉 cookie：後端 factory 模組不讀 cookie，原樣轉送會把瀏覽器的 cookie（含部署保護的 _vercel_jwt）送出去
const PASS_REQUEST = ["content-type", "accept", "accept-language", "authorization", "x-api-key", "x-passcode", "x-requested-with"];
const PASS_RESPONSE = ["content-type", "content-disposition", "etag", "last-modified"];

function readBody(req: IncomingMessage): Promise<Buffer> {
  return new Promise((resolve, reject) => {
    const chunks: Buffer[] = [];
    req.on("data", (c: Buffer) => chunks.push(c));
    req.on("end", () => resolve(Buffer.concat(chunks)));
    req.on("error", reject);
  });
}

export default async function handler(req: IncomingMessage & { query?: Record<string, string | string[]> }, res: ServerResponse) {
  const method = req.method ?? "GET";
  // 金絲雀判斷放在所有檢查之前：撿到誘餌的人多半亂猜路徑，會在白名單那關就被 404 擋下
  const canary = readCanary(process.env.SCANNER_CANARY, process.env.ORIGIN_KEY ?? "");
  const hdrs = flatHeaders(req);
  const rawUrl = req.url ?? "";
  const channel = canaryChannel(canary, hdrs, rawUrl.includes("?") ? rawUrl.slice(rawUrl.indexOf("?")) : "");
  if (channel) {
    const q0 = req.query ?? {};
    const path = `/api/backend/${String(q0.alias ?? "")}/${Array.isArray(q0.path) ? q0.path.join("/") : String(q0.path ?? "")}`.split(canary).join("[canary]");
    const ip = hdrs["x-real-ip"] ?? "";
    const ua = hdrs["user-agent"] ?? "";
    const { actor, cookie } = await biteFromNode(hdrs);
    await recordCanaryEvent({ kind: "canary", channel, ip, chain: hdrs["x-forwarded-for"] ?? "", method, path, ua, actor, country: hdrs["x-vercel-ip-country"] ?? "", headers: hdrs }, canary);
    // 之後 1 小時跟著記（_canary-follow.ts）；下面的轉送不會蓋掉 set-cookie
    if (cookie) res.setHeader("set-cookie", cookie);
    await sendCanaryAlert(STUDIO_SENTRY_DSN, { via: channel, path, ip }, { method, ua: ua.split(canary).join("[canary]") });
  }
  if (!ALLOWED_METHODS.includes(method)) {
    res.statusCode = 405;
    res.setHeader("allow", ALLOWED_METHODS.join(", "));
    res.setHeader("content-type", "application/json");
    res.end(JSON.stringify({ detail: "method not allowed" }));
    return;
  }
  const q = req.query ?? {};
  const alias = String(q.alias ?? "");
  const rawPath = Array.isArray(q.path) ? q.path.join("/") : String(q.path ?? "");
  // 結尾斜線要留著。FastAPI 的 redirect_slashes 會把少一個斜線的路徑 307 轉到
  // 正規形式，而 Location 不在 PASS_RESPONSE 裡（放它進去會把後端網址洩到瀏覽器），
  // 所以那個轉址無處可去，整條路等於不通。
  const trailing = rawPath.endsWith("/") ? "/" : "";
  const segments = rawPath.split("/").filter(Boolean);
  // 直接呼叫函式時 path 不經 rewrite，. 與 .. 會被 new URL() 解析成上一層、跳出來源網址的
  // 路徑前綴；反斜線與編碼過的斜線（%2F、%5C）一併擋掉
  if (/\\|%2f|%5c/i.test(rawPath) || segments.some((p) => p === "." || p === "..")) {
    res.statusCode = 400;
    res.setHeader("content-type", "application/json");
    res.end(JSON.stringify({ detail: "invalid path" }));
    return;
  }
  const parts = segments.map(encodeURIComponent);
  // 查表用 hasOwn，constructor、__proto__ 這類原型鏈上的名稱才不會被當成 alias
  const allowed = Object.hasOwn(ALLOWED_PREFIXES, alias) ? ALLOWED_PREFIXES[alias] : undefined;
  const origin = allowed && Object.hasOwn(ORIGINS, alias) ? ORIGINS[alias] : undefined;
  if (!allowed || !origin || !allowed.includes(segments[0] ?? "")) {
    res.statusCode = 404;
    res.setHeader("content-type", "application/json");
    res.end(JSON.stringify({ detail: "unknown backend" }));
    return;
  }
  const joined = segments.join("/");
  const methods = Object.hasOwn(ALLOWED_PATHS, joined) ? ALLOWED_PATHS[joined] : undefined;
  if (!methods) {
    res.statusCode = 404;
    res.setHeader("content-type", "application/json");
    res.end(JSON.stringify({ detail: "unknown backend" }));
    return;
  }
  if (!methods.includes(method)) {
    res.statusCode = 405;
    res.setHeader("allow", methods.join(", "));
    res.setHeader("content-type", "application/json");
    res.end(JSON.stringify({ detail: "method not allowed" }));
    return;
  }
  const incoming = new URL(req.url ?? "/", "http://local");
  const url = new URL(`${origin}/${parts.join("/")}${trailing}`);
  const search = new URLSearchParams(incoming.search);
  search.delete("alias");
  search.delete("path");
  url.search = search.toString();

  const headers = new Headers();
  for (const h of PASS_REQUEST) {
    const v = req.headers[h];
    if (typeof v === "string") headers.set(h, v);
  }
  const key = process.env.ORIGIN_KEY;
  if (key) headers.set("x-origin-key", key);
  const xff = req.headers["x-forwarded-for"];
  if (typeof xff === "string") headers.set("x-forwarded-for", xff);

  const abort = new AbortController();
  const init: RequestInit = { method, headers, redirect: "manual", signal: abort.signal };
  if (method !== "GET" && method !== "HEAD") init.body = await readBody(req);

  const upstream = await fetch(url, init);
  res.statusCode = upstream.status;
  res.setHeader("cache-control", "no-store");
  for (const h of PASS_RESPONSE) {
    const v = upstream.headers.get(h);
    if (v) res.setHeader(h, v);
  }
  // 上游的 Set-Cookie 不回瀏覽器：後端 factory 模組不發 cookie，照轉會讓後端能替整個上層網域種 cookie
  if (!upstream.body) {
    res.end();
    return;
  }
  res.on("close", () => {
    if (!res.writableFinished) abort.abort();
  });
  const reader = upstream.body.getReader();
  try {
    for (;;) {
      const { done, value } = await reader.read();
      if (done) break;
      res.write(value);
    }
  } catch (e) {
    if (!abort.signal.aborted) throw e;
  }
  res.end();
}
