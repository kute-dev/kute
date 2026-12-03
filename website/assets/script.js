(function () {
  // Sticky nav background on scroll
  var nav = document.querySelector('.nav');
  var onScroll = function () {
    if (window.scrollY > 8) nav.classList.add('scrolled');
    else nav.classList.remove('scrolled');
  };
  onScroll();
  window.addEventListener('scroll', onScroll, { passive: true });

  // Mobile nav toggle
  var toggle = document.querySelector('.nav-toggle');
  var links = document.querySelector('.nav-links');
  if (toggle && links) {
    var setOpen = function (open) {
      links.classList.toggle('open', open);
      links.style.display = open ? 'flex' : '';
      // The button's own state, not just the panel's: without this a screen
      // reader announces the same thing whether the menu is open or shut.
      toggle.setAttribute('aria-expanded', open ? 'true' : 'false');
    };
    toggle.addEventListener('click', function () {
      setOpen(!links.classList.contains('open'));
    });
    document.addEventListener('keydown', function (e) {
      if (e.key === 'Escape' && links.classList.contains('open')) {
        setOpen(false);
        toggle.focus();
      }
    });
    // An open menu covering the section you just jumped to is a trap on a
    // phone, so following a link closes it.
    links.addEventListener('click', function (e) {
      if (e.target && e.target.closest && e.target.closest('a')) setOpen(false);
    });
  }

  // Theme toggle (dark/light), persisted
  var themeBtn = document.querySelector('[data-theme-toggle]');
  var root = document.documentElement;
  var preferredLight = window.matchMedia('(prefers-color-scheme: light)');
  var currentTheme = function () {
    return root.getAttribute('data-theme') ||
      (preferredLight.matches ? 'light' : 'dark');
  };
  // localStorage throws, not returns null, when site data is blocked (Safari
  // private mode). Unguarded it killed this whole IIFE, and since the copy
  // buttons and scroll reveal are registered further down, a storage
  // exception left every .reveal section stuck at opacity 0 — a blank page.
  var store = {
    get: function (k) { try { return localStorage.getItem(k); } catch (e) { return null; } },
    set: function (k, v) { try { localStorage.setItem(k, v); } catch (e) {} }
  };
  var stored = store.get('kute-theme');
  if (stored) root.setAttribute('data-theme', stored);
  var syncThemePosters = function () {
    var theme = currentTheme();
    document.querySelectorAll('[data-poster-dark][data-poster-light]').forEach(function (video) {
      video.poster = video.getAttribute('data-poster-' + theme);
    });
  };
  syncThemePosters();
  if (themeBtn) {
    // Name the action rather than the control: a static "Toggle theme" never
    // told anyone which theme they were in or what pressing it would do.
    var relabel = function () {
      themeBtn.setAttribute('aria-label',
        currentTheme() === 'dark' ? 'Switch to light theme' : 'Switch to dark theme');
    };
    relabel();
    themeBtn.addEventListener('click', function () {
      root.setAttribute('data-theme', currentTheme() === 'dark' ? 'light' : 'dark');
      store.set('kute-theme', root.getAttribute('data-theme'));
      syncThemePosters();
      relabel();
    });
  }
  var onPreferredTheme = function () {
    if (!root.getAttribute('data-theme')) syncThemePosters();
  };
  if (preferredLight.addEventListener) preferredLight.addEventListener('change', onPreferredTheme);
  else if (preferredLight.addListener) preferredLight.addListener(onPreferredTheme);

  // Keep useful macOS/Linux commands in static HTML, then substitute the
  // Windows pair on the homepage and mark the relevant install-page section.
  // The full guide remains visible: platform detection is a hint, not a gate.
  var platform = (navigator.userAgentData && navigator.userAgentData.platform) ||
    navigator.platform || navigator.userAgent || '';
  var installOS = /windows|win32|win64/i.test(platform) ? 'windows' : 'unix';
  document.querySelectorAll('[data-install-options]').forEach(function (options) {
    options.hidden = options.getAttribute('data-install-options') !== installOS;
  });
  var matchedPlatformSection = null;
  document.querySelectorAll('[data-install-platform]').forEach(function (section) {
    var matched = section.getAttribute('data-install-platform') === installOS;
    section.classList.toggle('platform-match', matched);
    if (matched) matchedPlatformSection = section;
    var label = section.querySelector('.platform-match-label');
    if (label) label.hidden = !matched;
  });
  if (matchedPlatformSection) {
    var firstPlatformSection = matchedPlatformSection.parentNode.querySelector('[data-install-platform]');
    if (firstPlatformSection !== matchedPlatformSection) {
      matchedPlatformSection.parentNode.insertBefore(matchedPlatformSection, firstPlatformSection);
    }

    var matchedRailLink = document.querySelector('.guide-rail a[href="#' + matchedPlatformSection.id + '"]');
    if (matchedRailLink) {
      var railList = matchedRailLink.closest('ol');
      var firstPlatformLink = railList.querySelector('a[href="#macos-linux"], a[href="#windows"]');
      if (firstPlatformLink && firstPlatformLink !== matchedRailLink) {
        railList.insertBefore(matchedRailLink.parentNode, firstPlatformLink.parentNode);
      }
    }
  }

  // Copy-to-clipboard for install commands.
  // A live region carries the result: swapping the icon says nothing to a
  // screen reader, and the button's own label stays "Copy command" either way.
  var announcer = document.createElement('div');
  announcer.setAttribute('aria-live', 'polite');
  announcer.setAttribute('role', 'status');
  announcer.className = 'visually-hidden';
  document.body.appendChild(announcer);

  var TICK = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true"><path d="M20 6L9 17l-5-5"/></svg>';

  var copyText = function (text) {
    // navigator.clipboard is undefined outside a secure context, so over
    // file:// or plain http this throws rather than rejecting.
    if (navigator.clipboard && navigator.clipboard.writeText) {
      return navigator.clipboard.writeText(text);
    }
    return new Promise(function (resolve, reject) {
      var ta = document.createElement('textarea');
      ta.value = text;
      ta.setAttribute('readonly', '');
      ta.style.position = 'fixed';
      ta.style.opacity = '0';
      document.body.appendChild(ta);
      ta.select();
      var ok = false;
      try { ok = document.execCommand('copy'); } catch (e) { ok = false; }
      document.body.removeChild(ta);
      ok ? resolve() : reject(new Error('copy unavailable'));
    });
  };

  document.querySelectorAll('[data-copy]').forEach(function (btn) {
    // Captured once, at wire-up. Reading it inside the handler meant a second
    // click during the 1600ms window captured the tick and restored *that*,
    // leaving the button stuck as a checkmark.
    var original = btn.innerHTML;
    var timer = null;
    btn.addEventListener('click', function () {
      copyText(btn.getAttribute('data-copy')).then(function () {
        btn.classList.add('copied');
        btn.innerHTML = TICK;
        announcer.textContent = 'Copied to clipboard';
        clearTimeout(timer);
        timer = setTimeout(function () {
          btn.classList.remove('copied');
          btn.innerHTML = original;
          announcer.textContent = '';
        }, 1600);
      }).catch(function () {
        // Previously an unhandled rejection: the button simply did nothing
        // and never said why.
        announcer.textContent = 'Copy failed — select the command and copy it manually';
      });
    });
  });

  // Homepage product explorer. Its content is local, so tabs activate as the
  // arrow keys move focus; no loading delay makes manual activation useful.
  document.querySelectorAll('[data-explorer]').forEach(function (explorer) {
    var mainList = explorer.querySelector('.explorer-tabs');
    var mainTabs = Array.prototype.slice.call(mainList.querySelectorAll('[role="tab"]'));

    var resetMedia = function (root) {
      root.querySelectorAll('[data-explorer-video]').forEach(function (video) {
        video.pause();
        try { video.currentTime = 0; } catch (e) {}
        video.hidden = true;
        var frame = video.closest('[data-media-frame]');
        if (!frame) return;
        var play = frame.querySelector('[data-play-video]');
        frame.querySelectorAll('.theme-shot').forEach(function (image) { image.hidden = false; });
        if (play) play.hidden = false;
      });
    };

    var wireTabs = function (list, tabs, direction) {
      var activate = function (tab, focus) {
        tabs.forEach(function (candidate) {
          var selected = candidate === tab;
          candidate.setAttribute('aria-selected', selected ? 'true' : 'false');
          candidate.tabIndex = selected ? 0 : -1;
          var panel = document.getElementById(candidate.getAttribute('aria-controls'));
          if (panel) {
            if (!selected && !panel.hidden) resetMedia(panel);
            panel.hidden = !selected;
          }
        });
        if (focus) tab.focus();
        if (tab.scrollIntoView) tab.scrollIntoView({ block: 'nearest', inline: 'nearest' });
      };

      tabs.forEach(function (tab, index) {
        tab.addEventListener('click', function () { activate(tab, false); });
        tab.addEventListener('keydown', function (e) {
          var vertical = direction() === 'vertical';
          var previous = vertical ? e.key === 'ArrowUp' : e.key === 'ArrowLeft';
          var next = vertical ? e.key === 'ArrowDown' : e.key === 'ArrowRight';
          var target = -1;
          if (previous) target = (index - 1 + tabs.length) % tabs.length;
          if (next) target = (index + 1) % tabs.length;
          if (e.key === 'Home') target = 0;
          if (e.key === 'End') target = tabs.length - 1;
          if (target < 0) return;
          e.preventDefault();
          activate(tabs[target], true);
        });
      });
    };

    var narrow = window.matchMedia('(max-width: 720px)');
    var mainDirection = function () { return narrow.matches ? 'horizontal' : 'vertical'; };
    var setOrientation = function () { mainList.setAttribute('aria-orientation', mainDirection()); };
    setOrientation();
    if (narrow.addEventListener) narrow.addEventListener('change', setOrientation);
    else if (narrow.addListener) narrow.addListener(setOrientation);
    wireTabs(mainList, mainTabs, mainDirection);

    explorer.querySelectorAll('.explorer-subtabs').forEach(function (subList) {
      var subTabs = Array.prototype.slice.call(subList.querySelectorAll('[role="tab"]'));
      wireTabs(subList, subTabs, function () { return 'horizontal'; });
    });

    explorer.querySelectorAll('[data-play-video]').forEach(function (button) {
      button.addEventListener('click', function () {
        var frame = button.closest('[data-media-frame]');
        var video = frame.querySelector('[data-explorer-video]');
        if (!video) return;
        frame.querySelectorAll('.theme-shot').forEach(function (image) { image.hidden = true; });
        button.hidden = true;
        video.hidden = false;
        video.preload = 'metadata';
        var playing = video.play();
        if (playing && playing.catch) playing.catch(function () {});
      });
    });
  });

  // Launch video. The hero stays a theme-aware still; the video is dark-only
  // and carries a score, so it only ever plays on request, with sound, in a
  // modal. Phones in portrait get the 9:16 cut. Without JS (or <dialog>) the
  // link simply opens the 16:9 file.
  var launchDialog = document.querySelector('[data-launch-dialog]');
  if (launchDialog && typeof launchDialog.showModal === 'function') {
    var launchVideo = launchDialog.querySelector('video');
    var portrait = window.matchMedia('(max-aspect-ratio: 3/4)');
    document.querySelectorAll('[data-launch-open]').forEach(function (link) {
      link.addEventListener('click', function (event) {
        event.preventDefault();
        var vertical = portrait.matches;
        var src = vertical ? link.getAttribute('data-src-vertical') : link.getAttribute('href');
        if (launchVideo.getAttribute('src') !== src) {
          launchVideo.poster = link.getAttribute(vertical ? 'data-poster-vertical' : 'data-poster');
          launchVideo.src = src;
        }
        launchDialog.classList.toggle('is-vertical', vertical);
        launchDialog.showModal();
        var playing = launchVideo.play();
        if (playing && playing.catch) playing.catch(function () {});
      });
    });
    launchDialog.addEventListener('close', function () { launchVideo.pause(); });
    // A click on the backdrop lands on the <dialog> itself (it has no padding).
    launchDialog.addEventListener('click', function (event) {
      if (event.target === launchDialog) launchDialog.close();
    });
  }

  // Demo videos. The markup deliberately carries no autoplay attribute: these
  // replaced auto-looping GIFs, which had no way to stop them, and a visitor
  // who has asked for reduced motion should not be handed the same thing in a
  // different container. They stay paused on their poster with controls, and
  // play only if motion is welcome — and only while actually on screen, so
  // five terminal recordings aren't decoding at once.
  var demos = document.querySelectorAll('video[data-demo]');
  if (demos.length) {
    var wantsMotion = !(window.matchMedia &&
      window.matchMedia('(prefers-reduced-motion: reduce)').matches);
    if (wantsMotion && 'IntersectionObserver' in window) {
      var vio = new IntersectionObserver(function (entries) {
        entries.forEach(function (entry) {
          var v = entry.target;
          if (entry.isIntersecting) {
            // preload="none" until we actually want it.
            if (v.preload !== 'auto') v.preload = 'auto';
            // Rejects if the browser blocks autoplay; the controls remain.
            var p = v.play();
            if (p && p.catch) p.catch(function () {});
          } else if (!v.paused) {
            v.pause();
          }
        });
      }, { threshold: 0.25 });
      demos.forEach(function (v) { vio.observe(v); });
    }
  }

  // Guide contents rail: mark the section currently being read. The guide is
  // long enough that "where am I" is a real question, and the rail is the only
  // thing on the page that can answer it. Purely additive — every link still
  // works as an anchor without this.
  var railLinks = document.querySelectorAll('.guide-rail a[href^="#"]');
  if (railLinks.length && 'IntersectionObserver' in window) {
    var byId = {};
    var sections = [];
    railLinks.forEach(function (a) {
      var el = document.getElementById(a.getAttribute('href').slice(1));
      if (el) { byId[el.id] = a; sections.push(el); }
    });
    var visible = {};
    var mark = function () {
      // Topmost visible section wins. Two are on screen at once for most of a
      // scroll, and picking the last one to intersect would flip the highlight
      // backwards when scrolling up.
      var current = null;
      sections.forEach(function (el) {
        if (visible[el.id] && !current) current = el.id;
      });
      railLinks.forEach(function (a) { a.removeAttribute('aria-current'); });
      if (current && byId[current]) byId[current].setAttribute('aria-current', 'true');
    };
    var sio = new IntersectionObserver(function (entries) {
      entries.forEach(function (entry) { visible[entry.target.id] = entry.isIntersecting; });
      mark();
    }, { rootMargin: '-88px 0px -60% 0px' });
    sections.forEach(function (el) { sio.observe(el); });
    // The first callback fires while the browser is still scrolling to a
    // #hash, so a deep link lands with the previous section highlighted until
    // you scroll. Re-check once everything has settled.
    window.addEventListener('load', mark);
  }

  // Scroll reveal
  var revealEls = document.querySelectorAll('.reveal');
  if ('IntersectionObserver' in window && revealEls.length) {
    var io = new IntersectionObserver(function (entries) {
      entries.forEach(function (entry) {
        if (entry.isIntersecting) {
          entry.target.classList.add('in');
          io.unobserve(entry.target);
        }
      });
    }, { threshold: 0.12 });
    revealEls.forEach(function (el) { io.observe(el); });
  } else {
    revealEls.forEach(function (el) { el.classList.add('in'); });
  }
})();
