// restartspeaker.js: the "Restart speaker" button in Speaker settings and the
// storm banner's restart, the same rule as the phone page's (#1893).
//
// A plain reboot can leave some speakers dark until they have been without
// power for hours (an scm module with a warm-reset fault). The agent decides
// per speaker (internal/webui/boxrestart.go): a full reboot, or a restart of
// ST Reborn alone, and the app says which. Every other caller of RebootBox
// keeps the full reboot it needs (app_restart.go says why).
//
// deps: { plan(host, port), restart(host, port), reboot(host, port),
//         isMissingBinding(err) }, the api.js functions, injected so this
// module stays testable without the Wails runtime.

// restartPlanFor asks what a restart does on box: { mode: 'speaker' | 'agent',
// battery } or null when nobody can tell (an older agent or app build, or no
// answer). Never throws: the confirmation then reads as it always did.
export async function restartPlanFor(box, deps) {
  try {
    const p = await deps.plan(box.host, box.port);
    return p && (p.mode === 'speaker' || p.mode === 'agent') ? p : null;
  } catch {
    return null;
  }
}

// restartConfirmBody is the confirmation text for plan.
export function restartConfirmBody(t, plan) {
  if (plan && plan.mode === 'agent') {
    return t(plan.battery ? 'speaker.rebootAgentOnlyBodyBattery' : 'speaker.rebootAgentOnlyBody');
  }
  return t('speaker.rebootGenericBody');
}

// restartSpeaker restarts box the chassis-aware way. An app build without the
// new binding falls back to the full reboot it always did. Errors from the
// agent (an update in progress) are passed on.
export async function restartSpeaker(box, deps) {
  try {
    return await deps.restart(box.host, box.port);
  } catch (e) {
    if (!deps.isMissingBinding(e)) throw e;
    await deps.reboot(box.host, box.port);
    return { mode: 'speaker', battery: false, fallback: true };
  }
}

// restartAgentOnly says whether a restart result restarted ST Reborn alone.
export function restartAgentOnly(result) {
  return !!(result && result.mode === 'agent');
}

// restartDoneText is what to tell the user after a restart was accepted:
// fullText for a full reboot, the "only ST Reborn restarted" hint otherwise.
export function restartDoneText(t, result, name, fullText) {
  if (!restartAgentOnly(result)) return fullText;
  return t(result.battery ? 'speaker.restartingAgentOnlyToastBattery' : 'speaker.restartingAgentOnlyToast', { name });
}

// RESTART_HINT_MS keeps the agent-only hint up long enough to read it.
export const RESTART_HINT_MS = 12000;
