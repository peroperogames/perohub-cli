// Static one-time callback helper for perohub-cli OAuth login.
// Lives in its own same-origin file (matching CSP script-src 'self'), never
// calls pero-user, and never reads or writes browser storage.
// When state carries a relay token (r1.<relayId>.<nonce>), encrypts the
// one-time authorization code end-to-end with the CLI's ephemeral P-256
// public key and posts only ciphertext to same-origin /api/auth/cli-relay;
// falls back to displaying the manual phcode_ receipt if relay is unavailable.
(function () {
  const params = new URLSearchParams(window.location.search);
  const code = (params.get("code") || "").trim();
  const state = (params.get("state") || "").trim();
  const err = (params.get("error") || "").trim();

  // Scrub the one-time authorization code from the address bar and history.
  window.history.replaceState(null, "", window.location.pathname);

  const statusEl = document.getElementById("status");
  const receiptEl = document.getElementById("receipt");
  const copyBtn = document.getElementById("copyBtn");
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

  function showManualReceipt(prefix) {
    const receipt = buildReceipt();
    statusEl.textContent =
      (prefix ? prefix + " " : "")
      + "请复制下方一次性回执并提交给 perohub-cli auth login --complete-stdin：";
    receiptEl.textContent = receipt;
    receiptEl.hidden = false;
    copyBtn.hidden = false;

    copyBtn.onclick = async function () {
      try {
        await navigator.clipboard.writeText(receipt);
        copyBtn.textContent = "已复制（请尽快粘贴并在完成后关闭页面）";
      } catch (_) {
        copyBtn.textContent = "请手动全选上方回执复制";
      }
    };
  }

  const relayMatch = /^r1\.([A-Za-z0-9_-]{16,64})\.([A-Za-z0-9_-]{16,128})$/.exec(state);
  const subtle = window.crypto && window.crypto.subtle;
  if (!relayMatch || !subtle || typeof window.fetch !== "function") {
    showManualReceipt("授权成功！");
    return;
  }

  const relayId = relayMatch[1];
  const nonce = relayMatch[2];
  statusEl.textContent = "授权已接收，正在端到端加密回传至 Perohub CLI...";

  (async function completeRelay() {
    const keyRes = await window.fetch("/api/auth/cli-relay/" + encodeURIComponent(relayId) + "/key", {
      method: "POST",
      credentials: "omit",
      cache: "no-store",
      headers: { "Content-Type": "application/json", Accept: "application/json" },
      body: JSON.stringify({ nonce: nonce }),
    });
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

    const submitRes = await window.fetch("/api/auth/cli-relay/" + encodeURIComponent(relayId) + "/submit", {
      method: "POST",
      credentials: "omit",
      cache: "no-store",
      headers: { "Content-Type": "application/json", Accept: "application/json" },
      body: JSON.stringify({
        nonce: nonce,
        ephPublicKey: bytesToB64url(ephPubRaw),
        iv: bytesToB64url(iv),
        ciphertext: bytesToB64url(new Uint8Array(cipherBuf)),
      }),
    });
    if (!submitRes.ok) {
      throw new Error("relay_submit_" + submitRes.status);
    }

    statusEl.textContent = "登录授权已完成！终端 / AI Agent 将在 1~2 秒内自动登录，现在可以直接关闭此页面。";
    receiptEl.hidden = true;
    copyBtn.hidden = true;
    try {
      window.close();
    } catch (_) {
      // Browsers may block script-initiated close; the completion message stays visible.
    }
  })().catch(function () {
    showManualReceipt("自动回传未成功（可改用手动回执）。");
  });
})();
