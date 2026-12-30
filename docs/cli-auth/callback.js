// Static one-time callback helper for perohub-cli OAuth login.
// Lives in its own same-origin file (matching CSP script-src 'self'), never
// calls pero-user, and never reads or writes browser storage.
// When state carries a relay token (r1.<relayId>.<nonce>), encrypts the
// one-time authorization code end-to-end with the CLI's ephemeral P-256
// public key, posts only ciphertext to same-origin /api/auth/cli-relay, and
// counts down 3 seconds before attempting window.close(); falls back to
// displaying the manual phcode_ receipt with a non-sensitive diagnostic code
// if relay is unavailable.
(function () {
  const AUTO_CLOSE_SECONDS = 3;
  const CLOSE_FALLBACK_DELAY_MS = 300;
  const params = new URLSearchParams(window.location.search);
  const code = (params.get("code") || "").trim();
  const state = (params.get("state") || "").trim();
  const err = (params.get("error") || "").trim();

  // Scrub the one-time authorization code from the address bar and history.
  window.history.replaceState(null, "", window.location.pathname);

  const statusEl = document.getElementById("status");
  const substatusEl = document.getElementById("substatus");
  const receiptEl = document.getElementById("receipt");
  const copyBtn = document.getElementById("copyBtn");
  const returnLink = document.getElementById("returnLink");
  if (!statusEl || !receiptEl || !copyBtn) return;

  if (err) {
    statusEl.textContent = "飞书授权已取消或失败（error=" + err + "），请返回终端重试。";
    return;
  }
  if (!code || !state) {
    statusEl.textContent = "回调缺少必需的 code 或 state 参数，请返回终端重新发起登录。";
    return;
  }

  function bytesToB64url(bytes) {
    let binary = "";
    for (let i = 0; i < bytes.length; i += 1) {
      binary += String.fromCharCode(bytes[i]);
    }
    return btoa(binary).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/g, "");
  }

  function b64urlToBytes(str) {
    const pad = str.length % 4 === 0 ? "" : "=".repeat(4 - (str.length % 4));
    const b64 = str.replace(/-/g, "+").replace(/_/g, "/") + pad;
    const binary = atob(b64);
    const out = new Uint8Array(binary.length);
    for (let i = 0; i < binary.length; i += 1) {
      out[i] = binary.charCodeAt(i);
    }
    return out;
  }

  function buildReceipt() {
    const bytes = new TextEncoder().encode(JSON.stringify({ code: code, state: state }));
    return "phcode_" + bytesToB64url(bytes);
  }

  function classifyRelayError(error) {
    const msg = error && typeof error.message === "string" ? error.message : "";
    if (/^relay_(?:key|submit)_(?:\d{3}|invalid)$/.test(msg)) {
      return msg;
    }
    if (error && error.name === "TypeError") {
      return "relay_network_error";
    }
    return "relay_crypto_error";
  }

  function showManualReceipt(prefix) {
    const receipt = buildReceipt();
    statusEl.className = "";
    statusEl.textContent =
      (prefix ? prefix + " " : "")
      + "请复制下方一次性回执并提交给 perohub-cli auth login --complete-stdin：";
    if (substatusEl) {
      substatusEl.hidden = true;
      substatusEl.textContent = "";
    }
    receiptEl.textContent = receipt;
    receiptEl.hidden = false;
    copyBtn.hidden = false;
    if (returnLink) returnLink.hidden = true;

    copyBtn.onclick = async function () {
      try {
        await navigator.clipboard.writeText(receipt);
        copyBtn.textContent = "已复制（请尽快粘贴并在完成后关闭页面）";
      } catch (_) {
        copyBtn.textContent = "请手动全选上方回执复制";
      }
    };
  }

  function startAutoCloseCountdown() {
    let remaining = AUTO_CLOSE_SECONDS;
    if (substatusEl) {
      substatusEl.hidden = false;
      substatusEl.textContent = "页面将在 " + remaining + " 秒后自动关闭...";
    }

    const timerId = window.setInterval(function () {
      remaining -= 1;
      if (remaining > 0) {
        if (substatusEl) {
          substatusEl.textContent = "页面将在 " + remaining + " 秒后自动关闭...";
        }
        return;
      }

      window.clearInterval(timerId);
      if (substatusEl) {
        substatusEl.textContent = "正在自动关闭页面...";
      }
      try {
        window.close();
      } catch (_) {
        // Browsers may block script-initiated close; fall through to fallback hint.
      }
      window.setTimeout(function () {
        if (substatusEl) {
          substatusEl.textContent = "登录已完成，当前浏览器拦截了自动关闭，直接关闭此标签页返回终端即可。";
        }
        if (returnLink) returnLink.hidden = false;
      }, CLOSE_FALLBACK_DELAY_MS);
    }, 1000);
  }

  async function postJsonWithRetry(url, payload) {
    let lastError = null;
    for (let attempt = 0; attempt < 2; attempt += 1) {
      try {
        const res = await window.fetch(url, {
          method: "POST",
          credentials: "omit",
          cache: "no-store",
          headers: { "Content-Type": "application/json", Accept: "application/json" },
          body: JSON.stringify(payload),
        });
        if (attempt === 0 && (res.status >= 500 || res.status === 429)) {
          await new Promise(function (resolve) { window.setTimeout(resolve, 250); });
          continue;
        }
        return res;
      } catch (fetchErr) {
        lastError = fetchErr;
        if (attempt === 0) {
          await new Promise(function (resolve) { window.setTimeout(resolve, 250); });
          continue;
        }
      }
    }
    throw lastError || new TypeError("relay_network_error");
  }

  const relayMatch = /^r1\.([A-Za-z0-9_-]{16,64})\.([A-Za-z0-9_-]{16,128})$/.exec(state);
  const subtle = window.crypto && window.crypto.subtle;
  if (!relayMatch) {
    showManualReceipt("授权成功！（当前链接未启用自动回传 [no_relay_state]，请确认 perohub-cli 已升级至 v0.1.4+）");
    return;
  }
  if (!subtle) {
    showManualReceipt("授权成功！（当前浏览器不支持 Web Crypto [no_webcrypto]，建议用系统浏览器打开）");
    return;
  }
  if (typeof window.fetch !== "function") {
    showManualReceipt("授权成功！（当前浏览器不支持自动回传 [no_fetch]）");
    return;
  }

  const relayId = relayMatch[1];
  const nonce = relayMatch[2];
  statusEl.textContent = "授权已接收，正在端到端加密回传至 Perohub CLI...";

  (async function completeRelay() {
    const keyRes = await postJsonWithRetry(
      "/api/auth/cli-relay/" + encodeURIComponent(relayId) + "/key",
      { nonce: nonce },
    );
    if (!keyRes.ok) {
      throw new Error("relay_key_" + keyRes.status);
    }
    const keyBody = await keyRes.json();
    if (!keyBody || typeof keyBody.publicKey !== "string") {
      throw new Error("relay_key_invalid");
    }

    const cliPub = await subtle.importKey(
      "raw",
      b64urlToBytes(keyBody.publicKey),
      { name: "ECDH", namedCurve: "P-256" },
      false,
      [],
    );
    const ephPair = await subtle.generateKey(
      { name: "ECDH", namedCurve: "P-256" },
      true,
      ["deriveBits"],
    );
    const ephPubRaw = new Uint8Array(await subtle.exportKey("raw", ephPair.publicKey));
    const sharedBits = new Uint8Array(
      await subtle.deriveBits({ name: "ECDH", public: cliPub }, ephPair.privateKey, 256),
    );
    const label = new TextEncoder().encode("perohub-cli-relay-v1:" + relayId);
    const keyMaterial = new Uint8Array(sharedBits.length + label.length);
    keyMaterial.set(sharedBits, 0);
    keyMaterial.set(label, sharedBits.length);
    const aesKeyRaw = new Uint8Array(await subtle.digest("SHA-256", keyMaterial));
    const aesKey = await subtle.importKey("raw", aesKeyRaw, { name: "AES-GCM" }, false, ["encrypt"]);
    const iv = window.crypto.getRandomValues(new Uint8Array(12));
    const aad = new TextEncoder().encode(relayId);
    const plaintext = new TextEncoder().encode(JSON.stringify({ code: code, state: state }));
    const cipherBuf = await subtle.encrypt(
      { name: "AES-GCM", iv: iv, additionalData: aad },
      aesKey,
      plaintext,
    );

    const submitRes = await postJsonWithRetry(
      "/api/auth/cli-relay/" + encodeURIComponent(relayId) + "/submit",
      {
        nonce: nonce,
        ephPublicKey: bytesToB64url(ephPubRaw),
        iv: bytesToB64url(iv),
        ciphertext: bytesToB64url(new Uint8Array(cipherBuf)),
      },
    );
    if (!submitRes.ok) {
      throw new Error("relay_submit_" + submitRes.status);
    }

    statusEl.className = "ok";
    statusEl.textContent = "登录授权已完成！终端 / AI Agent 将在 1~2 秒内自动登录。";
    receiptEl.hidden = true;
    copyBtn.hidden = true;
    if (returnLink) returnLink.hidden = true;
    startAutoCloseCountdown();
  })().catch(function (relayErr) {
    const codeTag = classifyRelayError(relayErr);
    showManualReceipt("自动回传未成功（诊断码：" + codeTag + "，可改用手动回执）。");
  });
})();
