/*!
 * Go Admin Kit IM Widget (M2)
 * Usage:
 * <script src="https://your-gateway/im/widget/widget.js"
 *   data-app-key="demo"
 *   data-base=""  optional, default = script origin
 *   async></script>
 *
 * Optional context:
 *   GoAdminIM.setContext({ order_id: '...' })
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
  var FRAME_ID = 'goadmin-im-frame';
  var open = false;

  function ensureStyles() {
    if (document.getElementById('goadmin-im-style')) return;
    var css = document.createElement('style');
    css.id = 'goadmin-im-style';
    css.textContent =
      '#' + BTN_ID + '{position:fixed;right:20px;bottom:20px;z-index:2147483000;' +
      'width:56px;height:56px;border-radius:50%;border:0;cursor:pointer;' +
      'background:linear-gradient(135deg,#4f46e5,#7c3aed);color:#fff;font-size:22px;' +
      'box-shadow:0 10px 30px rgba(79,70,229,.45);display:flex;align-items:center;justify-content:center;}' +
      '#' + BTN_ID + ':hover{transform:scale(1.05);}' +
      '#' + FRAME_ID + '{position:fixed;right:20px;bottom:88px;z-index:2147483000;' +
      'width:380px;height:560px;max-width:calc(100vw - 24px);max-height:calc(100vh - 100px);' +
      'border:0;border-radius:16px;box-shadow:0 18px 50px rgba(15,23,42,.25);display:none;background:#fff;}' +
      '@media (max-width:480px){#' + FRAME_ID + '{right:0;bottom:0;width:100vw;height:100vh;border-radius:0;max-height:none;}}';
    document.head.appendChild(css);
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
    }
  }

  function frameSrc() {
    var parentOrigin = encodeURIComponent(location.origin);
    var q = 'app_key=' + encodeURIComponent(APP_KEY) + '&parent_origin=' + parentOrigin;
    // Pass page source on first load (iframe may boot before postMessage)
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
    document.body.appendChild(frame);
    return frame;
  }

  function setOpen(next) {
    open = next;
    var frame = ensureFrame();
    var btn = document.getElementById(BTN_ID);
    frame.style.display = open ? 'block' : 'none';
    if (btn) btn.textContent = open ? '×' : '💬';
    if (open) {
      pushContextToFrame();
      frame.contentWindow && frame.contentWindow.postMessage({ type: 'goadmin-im-open' }, '*');
    }
  }

  function boot() {
    ensureStyles();
    if (document.getElementById(BTN_ID)) return;
    var btn = document.createElement('button');
    btn.id = BTN_ID;
    btn.type = 'button';
    btn.setAttribute('aria-label', '打开在线客服');
    btn.textContent = '💬';
    btn.addEventListener('click', function () {
      setOpen(!open);
    });
    document.body.appendChild(btn);

    // Fetch site widget theme/position config asynchronously (non-blocking).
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
            btn.style.right = 'auto';
            btn.style.left = '20px';
            var fr = document.getElementById(FRAME_ID);
            if (fr) { fr.style.right = 'auto'; fr.style.left = '20px'; }
          }
          if (cfg.launcher_text) {
            btn.setAttribute('title', cfg.launcher_text);
            btn.setAttribute('aria-label', cfg.launcher_text);
          }
        })
        .catch(function () { /* ignore */ });
    } catch (e) { /* ignore */ }

    window.addEventListener('message', function (ev) {
      var data = ev.data || {};
      if (data.type === 'goadmin-im-close') setOpen(false);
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
      getContext: function () { return pageContext(); },
    };
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', boot);
  } else {
    boot();
  }
})();
