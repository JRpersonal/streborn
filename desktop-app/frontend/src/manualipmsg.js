// manualipmsg.js: the words for a failed "Connect by address".
//
// AddBoxByIP answers a failed connect in English. When the Go side found the
// PC itself to be the likely cause on a Mac (the Local Network permission,
// #2671), its answer carries that advice, and the owner needs the steps in
// their language instead of "check the address" for an address that was
// right. Anything else keeps the generic line.

// The Go advice (desktop-app/pcnetwork.go macLocalNetworkAdvice) names the
// permission in these words; matching them keeps the two in step without a
// second error channel.
const MAC_PERMISSION_MARK = 'Local Network permission';

// manualIpErrorKey picks the i18n key for a rejected AddBoxByIP.
export function manualIpErrorKey(err) {
  const msg = typeof err === 'string' ? err : String((err && err.message) || err || '');
  return msg.includes(MAC_PERMISSION_MARK) ? 'speaker.manualIpMacPermission' : 'speaker.manualIpNotFound';
}
