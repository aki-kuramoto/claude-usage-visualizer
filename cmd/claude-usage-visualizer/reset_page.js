// What the app does on claude.ai's usage page for its "Reset the Limits…"
// button. The window evaluates this file as a function and calls it with one
// of these:
//
//   'look'     only tell what the page shows
//   'open'     press the reset button, which opens the site's confirmation
//   'confirm'  press the button that uses the reset, in that confirmation
//   'cancel'   press the confirmation's other button
//
// Each answers, as JSON, what the page showed at that moment, and whether the
// button asked for was pressed. A button is pressed only when exactly one
// fits: when the page has changed, nothing is pressed.
//
// The site's data-testid and similar attributes are used, not its text, so
// that it works in every language. They are not a published interface (seen on
// 2026-12-25).
(action) => {
  const usable = (b) => !b.disabled && b.getAttribute('aria-disabled') !== 'true';
  const text = (e) => (e ? e.innerText.replace(/\s+/g, ' ').trim() : '');
  const answer = (state, more) => JSON.stringify({ state, pressed: false, ...more });
  const press = (state, button, more) => {
    button.click();
    return answer(state, { ...more, pressed: true });
  };

  if (/^\/(login|sso|oauth|magic-link)/.test(location.pathname)) return answer('login');

  // The confirmation. data-open goes away as soon as it starts to close.
  const dialogs = [...document.querySelectorAll('[role="alertdialog"][data-open]')]
    .filter((d) => d.querySelector('[data-testid^="ce-confirm"]'));
  if (dialogs.length > 1) return answer('unknown');
  if (dialogs.length === 1) {
    const dialog = dialogs[0];
    const footer = (variant) => [...dialog.querySelectorAll(
      `[data-cds-part="dialog-footer"] button[data-cds-variant="${variant}"]`)].filter(usable);
    const use = footer('primary');
    const cancel = footer('secondary');
    if (use.length !== 1 || cancel.length !== 1) return answer('unknown');
    const words = {
      title: text(dialog.querySelector('h2')),
      message: [...dialog.querySelectorAll('p')].map(text).filter(Boolean).join('\n\n'),
      use: text(use[0]),
      cancel: text(cancel[0]),
    };
    if (action === 'confirm') return press('confirm', use[0], words);
    if (action === 'cancel') return press('confirm', cancel[0], words);
    return answer('confirm', words);
  }

  // What the site says after a reset: a notice such as "Limits reset."
  const notice = document.querySelector('[data-cds="Toast"] [role="dialog"][data-front]');
  const result = notice ? [...notice.querySelectorAll('h2, p')].map(text).filter(Boolean).join(' ') : '';
  // aria-haspopup: only a button that asks before using the reset.
  const buttons = [...document.querySelectorAll('button[data-testid="ce2-use"]')].filter(usable);
  if (buttons.length > 1) return answer('several', { result });
  if (buttons.length === 1) {
    if (buttons[0].getAttribute('aria-haspopup') !== 'dialog') return answer('unknown', { result });
    if (action === 'open') return press('ready', buttons[0], { result });
    return answer('ready', { result });
  }
  // The site says that there is no reset.
  if (document.querySelector('[data-testid="ce2-empty"]')) return answer('empty', { result });
  // The usage bars are there, so the page has loaded, without a reset to use.
  if (document.querySelector('[data-perf-screen="usage"] [role="meter"]')) return answer('none', { result });
  return answer('loading');
}
