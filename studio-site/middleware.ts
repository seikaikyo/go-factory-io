import { canaryChannel, readCanary, recordCanaryEvent, sendCanaryAlert, STUDIO_SENTRY_DSN } from "./api/_canary.js";
import { actorId, cookieActor, hasMarks, isMarked, mark, shouldMark } from "./api/_canary-follow.js";

/* Vercel Routing Middleware（不依框架，專案根目錄的 middleware.ts）。頁面是靜態檔，
   不經過任何函式，只有這裡看得到每個請求。咬餌後 1 小時，同一個雜湊編號的請求記成 follow。
   誘餌與金絲雀的紀錄、告警、cookie 仍由 api/ 的函式處理，這裡碰到它們不寫紀錄。 */

type RequestContext = { waitUntil?: (promise: Promise<unknown>) => void };

// 照原本的 rewrite 與函式繼續走。等同 @vercel/functions 的 next()（原始碼就是帶這個標頭的空回應），
// 不為一行多裝套件；Node 執行環境什麼都不回傳時 vercel dev 會直接回空白 200
const pass = () => new Response(null, { headers: { "x-middleware-next": "1" } });

export default async function middleware(request: Request, context?: RequestContext): Promise<Response> {
  const url = new URL(request.url);
  const h = request.headers;
  const canary = readCanary(process.env.SCANNER_CANARY, process.env.ORIGIN_KEY ?? "");
  const ip = h.get("x-real-ip") ?? "";
  const ua = h.get("user-agent") ?? "";
  const p = url.pathname;
  const toBackend = p === "/api/backend" || p.startsWith("/api/backend/");
  const channel = canaryChannel(canary, Object.fromEntries(h), url.search);
  const isBite = p === "/.env" || p === "/api/decoy-env" || (toBackend && channel !== "");
  if (isBite) {
    // 函式那邊的記憶體這裡看不到，在 middleware 自己的記憶體也標一次：不留 cookie 的工具
    // 落在同一個 middleware 執行個體時也跟得到
    if (shouldMark(ua)) mark(await actorId(h, ip));
    return pass();
  }
  if (channel) {
    // 頁面或其他不經轉送函式的路徑帶著金絲雀：函式看不到，這裡自己記錄、告警，再照常放行。
    // 路徑不含查詢字串（金絲雀可能就在裡面）
    const actor = await actorId(h, ip);
    if (shouldMark(ua)) mark(actor);
    await recordCanaryEvent({
      kind: "canary",
      channel,
      ip,
      chain: h.get("x-forwarded-for") ?? "",
      method: request.method,
      path: p,
      ua,
      actor,
      country: h.get("x-vercel-ip-country") ?? "",
      headers: Object.fromEntries(h),
    }, canary);
    await sendCanaryAlert(STUDIO_SENTRY_DSN, { via: channel, path: p, ip }, { method: request.method, ua: ua.split(canary).join("[canary]") });
    return pass();
  }
  // 沒被標記的請求：cookie 不對、記憶體也沒有標記，就不算雜湊直接放行
  const fromCookie = await cookieActor(h.get("cookie"));
  if (!fromCookie && !hasMarks()) return pass();
  const actor = fromCookie || (await actorId(h, ip));
  if (!actor || !(fromCookie || isMarked(actor))) return pass();
  const write = recordCanaryEvent({
    kind: "follow",
    channel: "",
    ip,
    chain: h.get("x-forwarded-for") ?? "",
    method: request.method,
    path: p + url.search,
    ua,
    actor,
  }, canary);
  // 寫入放到回應之後，不拖慢對方的請求（也不讓他從回應時間看出被記錄）
  context?.waitUntil?.(write);
  return pass();
}

// 靜態檔不經過：打包後的 /assets/、平台的 /_vercel/、圖片、字型、樣式、腳本、favicon、manifest。
// 腳本也排除：根目錄的 js（service worker、workbox、頁面腳本）每次瀏覽都會載入，不是攻擊路徑。
// runtime 要寫明：專案建立早於 2026-09-01 時，Vercel CLI 63.1.2 不寫就當 edge
export const config = {
  runtime: "nodejs",
  matcher: [
    "/((?!assets/|_vercel/|favicon\\.ico|.*\\.(?:png|jpe?g|gif|svg|webp|avif|ico|woff2?|ttf|css|map|js|mjs|webmanifest)$).*)",
  ],
};
