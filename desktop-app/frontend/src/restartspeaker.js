// restartspeaker.js: the "Restart speaker" button in Speaker settings and the
// storm banner's restart, the same rule as the phone page's (#1893).
//
// A plain reboot can leave some speakers dark until they have been without
// power for hours (an scm module with a warm-reset fault). The agent decides
// per speaker (internal/webui/boxrestart.go): a full reboot, or a restart of
// ST Reborn alone, and the app says which.
//
// The flows that need the Bose firmware itself to start again (a restored
// preset store, a cloud address, a repaired name, the rival-tool cleanup, the
// SSH close) ask the same plan first. Where it says ST Reborn alone, they do
// not restart the speaker by software at all: each does its own part and asks
// the owner to unplug the speaker for about ten seconds, or on a Portable to
// hold AUX on the charger (unplugNeeded / unplugText below). An agent without
// the plan keeps the full reboot (app_restart.go says why).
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

// unplugNeeded says whether a flow that ends in a restart must leave that
// restart to the owner on this speaker: the plan (restartPlanFor) restarts
// ST Reborn alone there, because a software reboot can leave it dark for
// hours. No plan (an older agent or app build, no answer) means the full
// reboot as always.
export function unplugNeeded(plan) {
  return !!(plan && plan.mode === 'agent');
}

// unplugText is what such a flow tells the owner: what it did that waits for
// the restart (pendingKey, with name and vars; '' for nothing), then how to
// restart this speaker by hand: unplug it, or on a battery speaker the
// charger and the AUX key.
export function unplugText(t, plan, name, pendingKey, vars) {
  const how = t(plan && plan.battery ? 'speaker.unplugToFinishBattery' : 'speaker.unplugToFinish', { name });
  if (!pendingKey) return how;
  return `${t(pendingKey, { ...(vars || {}), name })} ${how}`;
}

// UNPLUG_HINT_MS keeps the unplug instruction up long enough to read it and
// walk to the speaker with it in mind.
export const UNPLUG_HINT_MS = 20000;

// splitByRestart sorts boxes by their plans (restartPlansFor, same order):
// restarting are the ones a flow restarts by software, held the ones whose
// restart is left to the owner.
export function splitByRestart(boxes, plans) {
  const restarting = [];
  const held = [];
  (boxes || []).forEach((b, i) => (unplugNeeded(plans && plans[i]) ? held : restarting).push(b));
  return { restarting, held };
}

// restartPlansFor asks the plan of every box at once: one entry per box, in
// order, null where nobody can tell.
export function restartPlansFor(boxes, deps) {
  return Promise.all((boxes || []).map((b) => restartPlanFor(b, deps)));
}
