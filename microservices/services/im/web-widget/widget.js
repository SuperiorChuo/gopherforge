/*!
 * Go Admin Kit IM Widget (Phase 2)
 * Usage:
 * <script src="https://your-gateway/im/widget/widget.js"
 *   data-app-key="demo"
 *   data-base=""  optional, default = script origin
 *   async></script>
 *
 * Optional API:
 *   GoAdminIM.setContext({ order_id: '...' })
 *   GoAdminIM.identify({ user_id: '1001', signature: '<hmac-sha256-hex>', name: '张三', phone: '138...' })
 * Auto-collected: page_url, page_title, referrer, parent_origin
 */
(function () {
  'use strict';

  var SCRIPT = document.currentScript;
  if (!SCRIPT) {
    var scripts = document.getElementsByTagName('script');
    SCRIPT = scripts[scripts.length - 1];
  }

  var APP_KEY = (SCRIPT && SCRIPT.getAttribute('data-app-key')) || 'demo';
  var BASE = (SCRIPT && SCRIPT.getAttribute('data-base')) || '';
  if (!BASE && SCRIPT && SCRIPT.src) {
    try {
      var u = new URL(SCRIPT.src);
      BASE = u.origin;
    } catch (e) {
      BASE = '';
    }
  }

  var BTN_ID = 'goadmin-im-launcher';
  var BADGE_ID = 'goadmin-im-badge';
  var TOAST_ID = 'goadmin-im-toast';
  var FRAME_ID = 'goadmin-im-frame';
  var open = false;
  var launcherLabel = '';
  var widgetPosition = 'right';

  function ensureStyles() {
    if (document.getElementById('goadmin-im-style')) return;
    var css = document.createElement('style');
    css.id = 'goadmin-im-style';
    css.textContent =
      '#' + BTN_ID + '{position:fixed;right:20px;bottom:20px;z-index:2147483000;' +
      'min-width:56px;height:56px;border-radius:999px;border:0;cursor:pointer;padding:0 16px;' +
      'background:linear-gradient(135deg,#4f46e5,#7c3aed);color:#fff;font-size:15px;font-weight:600;' +
      'box-shadow:0 10px 30px rgba(79,70,229,.42);display:inline-flex;align-items:center;justify-content:center;gap:8px;' +
      'font-family:system-ui,-apple-system,sans-serif;transition:transform .16s ease,box-shadow .16s ease;}' +
      '#' + BTN_ID + '.is-icon-only{width:56px;padding:0;font-size:22px;}' +
      '#' + BTN_ID + ':hover{transform:translateY(-2px);box-shadow:0 14px 34px rgba(79,70,229,.5);}' +
      '#' + BADGE_ID + '{position:absolute;top:-5px;right:-4px;min-width:20px;height:20px;padding:0 5px;' +
      'border-radius:999px;background:#ef4444;color:#fff;font-size:11px;font-weight:700;line-height:20px;' +
      'text-align:center;box-shadow:0 2px 6px rgba(239,68,68,.55);display:none;}' +
      '#' + TOAST_ID + '{position:fixed;right:20px;bottom:86px;z-index:2147483000;max-width:260px;' +
      'background:#fff;color:#0f172a;border:1px solid #e2e8f0;border-radius:12px;padding:10px 12px;' +
      'box-shadow:0 12px 32px rgba(15,23,42,.18);font-size:13px;line-height:1.45;cursor:pointer;display:none;' +
      'font-family:system-ui,-apple-system,sans-serif;}' +
      '#' + TOAST_ID + ' .goadmin-im-toast-title{font-size:11px;color:#64748b;margin-bottom:2px;font-weight:600;}' +
      '#' + FRAME_ID + '{position:fixed;right:20px;bottom:88px;z-index:2147483000;' +
      'width:386px;height:580px;max-width:calc(100vw - 24px);max-height:calc(100vh - 104px);' +
      'border:0;border-radius:16px;box-shadow:0 18px 50px rgba(15,23,42,.25);display:none;background:#fff;}' +
      '@media (max-width:480px){#' + FRAME_ID + '{right:0;bottom:0;width:100vw;height:100vh;border-radius:0;max-height:none;}}';
    document.head.appendChild(css);
  }

  function applyPosition(el) {
    if (!el) return;
    if (widgetPosition === 'left') {
      el.style.right = 'auto';
      el.style.left = '20px';
    } else {
      el.style.left = 'auto';
      el.style.right = '20px';
    }
  }

  function paintLauncherButton(btn) {
    if (!btn) return;
    var badge = document.getElementById(BADGE_ID);
    var labelEl = btn.querySelector('.goadmin-im-label');
    var iconEl = btn.querySelector('.goadmin-im-icon');
    if (open) {
      btn.classList.add('is-icon-only');
      if (iconEl) iconEl.textContent = '×';
      if (labelEl) labelEl.style.display = 'none';
    } else if (launcherLabel) {
      btn.classList.remove('is-icon-only');
      if (iconEl) iconEl.textContent = '💬';
      if (labelEl) {
        labelEl.textContent = launcherLabel;
        labelEl.style.display = 'inline';
      }
    } else {
      btn.classList.add('is-icon-only');
      if (iconEl) iconEl.textContent = '💬';
      if (labelEl) labelEl.style.display = 'none';
    }
    if (badge && open) {
      badge.style.display = 'none';
      badge.textContent = '';
    }
  }

  function setUnread(count, preview) {
    if (open) return;
    var badge = document.getElementById(BADGE_ID);
    if (badge) {
      if (count > 0) {
        badge.textContent = count > 99 ? '99+' : String(count);
        badge.style.display = 'inline-block';
      } else {
        badge.style.display = 'none';
      }
    }
    var toast = document.getElementById(TOAST_ID);
    if (toast && count > 0 && preview) {
      applyPosition(toast);
      toast.innerHTML = '';
      var tTitle = document.createElement('div');
      tTitle.className = 'goadmin-im-toast-title';
      tTitle.textContent = '在线客服新消息';
      var tBody = document.createElement('div');
      tBody.textContent = String(preview).slice(0, 80);
      toast.appendChild(tTitle);
      toast.appendChild(tBody);
      toast.style.display = 'block';
    }
  }

  function hideToast() {
    var toast = document.getElementById(TOAST_ID);
    if (toast) toast.style.display = 'none';
  }

  function pageContext() {
    var custom = window.__GOADMIN_IM_CONTEXT__ || {};
    return Object.assign({
      page_url: location.href,
      page: location.href,
      page_title: document.title || '',
      referrer: document.referrer || '',
      parent_origin: location.origin,
      channel: 'web_widget',
    }, custom);
  }

  function pushContextToFrame() {
    var frame = document.getElementById(FRAME_ID);
    if (frame && frame.contentWindow) {
      frame.contentWindow.postMessage({
        type: 'goadmin-im-context',
        context: pageContext(),
      }, '*');
      if (window.__GOADMIN_IM_IDENTITY__) {
        frame.contentWindow.postMessage({
          type: 'goadmin-im-identify',
          identity: window.__GOADMIN_IM_IDENTITY__,
        }, '*');
      }
    }
  }

  function frameSrc() {
    var parentOrigin = encodeURIComponent(location.origin);
    var q = 'app_key=' + encodeURIComponent(APP_KEY) + '&parent_origin=' + parentOrigin;
    try {
      q += '&page_url=' + encodeURIComponent(location.href);
      q += '&page_title=' + encodeURIComponent(document.title || '');
      if (document.referrer) {
        q += '&referrer=' + encodeURIComponent(document.referrer);
      }
    } catch (e) { /* ignore */ }
    return (BASE || '') + '/im/widget/frame.html?' + q;
  }

  function ensureFrame() {
    var frame = document.getElementById(FRAME_ID);
    if (frame) return frame;
    frame = document.createElement('iframe');
    frame.id = FRAME_ID;
    frame.title = '在线客服';
    frame.allow = 'clipboard-write';
    frame.src = frameSrc();
    applyPosition(frame);
    document.body.appendChild(frame);
    return frame;
  }

  function setOpen(next) {
    open = next;
    var frame = ensureFrame();
    var btn = document.getElementById(BTN_ID);
    frame.style.display = open ? 'block' : 'none';
    paintLauncherButton(btn);
    if (open) {
      hideToast();
      pushContextToFrame();
      frame.contentWindow && frame.contentWindow.postMessage({ type: 'goadmin-im-open' }, '*');
    } else {
      frame.contentWindow && frame.contentWindow.postMessage({ type: 'goadmin-im-closed' }, '*');
    }
  }

  function boot() {
    ensureStyles();
    if (document.getElementById(BTN_ID)) return;
    var btn = document.createElement('button');
    btn.id = BTN_ID;
    btn.type = 'button';
    btn.className = 'is-icon-only';
    btn.setAttribute('aria-label', '打开在线客服');
    var icon = document.createElement('span');
    icon.className = 'goadmin-im-icon';
    icon.textContent = '💬';
    var label = document.createElement('span');
    label.className = 'goadmin-im-label';
    label.style.display = 'none';
    var badge = document.createElement('span');
    badge.id = BADGE_ID;
    btn.appendChild(icon);
    btn.appendChild(label);
    btn.appendChild(badge);
    btn.addEventListener('click', function () {
      setOpen(!open);
    });
    document.body.appendChild(btn);

    var toast = document.createElement('div');
    toast.id = TOAST_ID;
    toast.addEventListener('click', function () {
      setOpen(true);
    });
    document.body.appendChild(toast);

    try {
      fetch((BASE || '') + '/api/v1/im/widget/config?app_key=' + encodeURIComponent(APP_KEY) + '&parent_origin=' + encodeURIComponent(location.origin))
        .then(function (r) { return r.ok ? r.json() : null; })
        .then(function (payload) {
          var raw = payload && payload.data && payload.data.widget_config;
          if (!raw) return;
          var cfg = typeof raw === 'string' ? JSON.parse(raw) : raw;
          if (cfg.primary_color && /^#[0-9a-fA-F]{3,8}$/.test(cfg.primary_color)) {
            btn.style.background = cfg.primary_color;
          }
          if (cfg.position === 'left') {
            widgetPosition = 'left';
            applyPosition(btn);
            applyPosition(toast);
            applyPosition(document.getElementById(FRAME_ID));
          }
          if (cfg.launcher_text && String(cfg.launcher_text).trim()) {
            launcherLabel = String(cfg.launcher_text).trim();
            btn.setAttribute('title', launcherLabel);
            btn.setAttribute('aria-label', launcherLabel);
            paintLauncherButton(btn);
          }
        })
        .catch(function () { /* ignore */ });
    } catch (e) { /* ignore */ }

    window.addEventListener('message', function (ev) {
      var data = ev.data || {};
      if (data.type === 'goadmin-im-close') setOpen(false);
      if (data.type === 'goadmin-im-unread') {
        setUnread(Number(data.count || 0), data.preview || '');
      }
      if (data.type === 'goadmin-im-ready' || data.type === 'goadmin-im-need-context') {
        pushContextToFrame();
      }
    });

    window.GoAdminIM = {
      open: function () { setOpen(true); },
      close: function () { setOpen(false); },
      toggle: function () { setOpen(!open); },
      setContext: function (ctx) {
        window.__GOADMIN_IM_CONTEXT__ = ctx || {};
        pushContextToFrame();
      },
      identify: function (identity) {
        window.__GOADMIN_IM_IDENTITY__ = identity || {};
        pushContextToFrame();
      },
      getContext: function () { return pageContext(); },
    };
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', boot);
  } else {
    boot();
  }
})();
