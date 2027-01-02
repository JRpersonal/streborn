// The small QR code of the PayPal link beside the PayPal button: most people
// are logged in to PayPal on their phone, not on the computer STR runs on.
//
// The link never changes, so the code is a fixed drawing: black modules on
// white with the quiet zone of four modules the standard asks for, white in
// every theme. desktop-app/donateqr_test.go proves that it encodes exactly
// DONATE_URLS.paypal (donate.js) and prints the new path when that changes.
import { t } from './i18n/index.js';
import { escapeHtml, escapeAttr } from './utils.js';
import './donateqr.css';

const PAYPAL_QR_SIZE = 33;
const PAYPAL_QR_PATH = 'M4 4h7v1h-7zM12 4h1v1h-1zM14 4h3v1h-3zM18 4h1v1h-1zM20 4h1v1h-1zM22 4h7v1h-7zM4 5h1v1h-1zM10 5h1v1h-1zM12 5h1v1h-1zM14 5h3v1h-3zM20 5h1v1h-1zM22 5h1v1h-1zM28 5h1v1h-1zM4 6h1v1h-1zM6 6h3v1h-3zM10 6h1v1h-1zM12 6h2v1h-2zM16 6h4v1h-4zM22 6h1v1h-1zM24 6h3v1h-3zM28 6h1v1h-1zM4 7h1v1h-1zM6 7h3v1h-3zM10 7h1v1h-1zM13 7h4v1h-4zM20 7h1v1h-1zM22 7h1v1h-1zM24 7h3v1h-3zM28 7h1v1h-1zM4 8h1v1h-1zM6 8h3v1h-3zM10 8h1v1h-1zM12 8h1v1h-1zM14 8h2v1h-2zM17 8h2v1h-2zM20 8h1v1h-1zM22 8h1v1h-1zM24 8h3v1h-3zM28 8h1v1h-1zM4 9h1v1h-1zM10 9h1v1h-1zM14 9h1v1h-1zM16 9h2v1h-2zM22 9h1v1h-1zM28 9h1v1h-1zM4 10h7v1h-7zM12 10h1v1h-1zM14 10h1v1h-1zM16 10h1v1h-1zM18 10h1v1h-1zM20 10h1v1h-1zM22 10h7v1h-7zM15 11h1v1h-1zM17 11h2v1h-2zM20 11h1v1h-1zM4 12h1v1h-1zM7 12h7v1h-7zM17 12h2v1h-2zM20 12h2v1h-2zM24 12h1v1h-1zM26 12h3v1h-3zM4 13h2v1h-2zM7 13h3v1h-3zM14 13h2v1h-2zM19 13h1v1h-1zM23 13h5v1h-5zM5 14h1v1h-1zM7 14h1v1h-1zM9 14h5v1h-5zM17 14h3v1h-3zM21 14h2v1h-2zM24 14h2v1h-2zM28 14h1v1h-1zM4 15h2v1h-2zM7 15h1v1h-1zM9 15h1v1h-1zM12 15h3v1h-3zM16 15h1v1h-1zM19 15h1v1h-1zM22 15h1v1h-1zM25 15h4v1h-4zM4 16h2v1h-2zM7 16h2v1h-2zM10 16h5v1h-5zM17 16h2v1h-2zM20 16h1v1h-1zM22 16h1v1h-1zM28 16h1v1h-1zM4 17h4v1h-4zM9 17h1v1h-1zM14 17h1v1h-1zM16 17h2v1h-2zM19 17h1v1h-1zM21 17h1v1h-1zM24 17h1v1h-1zM27 17h1v1h-1zM4 18h2v1h-2zM7 18h1v1h-1zM10 18h2v1h-2zM17 18h1v1h-1zM19 18h2v1h-2zM24 18h5v1h-5zM4 19h1v1h-1zM6 19h2v1h-2zM9 19h1v1h-1zM14 19h1v1h-1zM16 19h1v1h-1zM18 19h1v1h-1zM21 19h3v1h-3zM25 19h2v1h-2zM28 19h1v1h-1zM4 20h1v1h-1zM7 20h1v1h-1zM10 20h3v1h-3zM14 20h3v1h-3zM18 20h1v1h-1zM20 20h5v1h-5zM26 20h2v1h-2zM12 21h1v1h-1zM15 21h1v1h-1zM18 21h1v1h-1zM20 21h1v1h-1zM24 21h1v1h-1zM26 21h2v1h-2zM4 22h7v1h-7zM12 22h2v1h-2zM16 22h2v1h-2zM20 22h1v1h-1zM22 22h1v1h-1zM24 22h1v1h-1zM28 22h1v1h-1zM4 23h1v1h-1zM10 23h1v1h-1zM12 23h1v1h-1zM15 23h1v1h-1zM17 23h1v1h-1zM19 23h2v1h-2zM24 23h1v1h-1zM28 23h1v1h-1zM4 24h1v1h-1zM6 24h3v1h-3zM10 24h1v1h-1zM12 24h5v1h-5zM19 24h6v1h-6zM27 24h2v1h-2zM4 25h1v1h-1zM6 25h3v1h-3zM10 25h1v1h-1zM12 25h1v1h-1zM16 25h2v1h-2zM19 25h4v1h-4zM27 25h2v1h-2zM4 26h1v1h-1zM6 26h3v1h-3zM10 26h1v1h-1zM15 26h2v1h-2zM18 26h2v1h-2zM24 26h5v1h-5zM4 27h1v1h-1zM10 27h1v1h-1zM13 27h2v1h-2zM16 27h1v1h-1zM18 27h1v1h-1zM21 27h4v1h-4zM26 27h3v1h-3zM4 28h7v1h-7zM12 28h2v1h-2zM16 28h2v1h-2zM20 28h3v1h-3zM25 28h1v1h-1zM28 28h1v1h-1z';

// paypalQrHTML renders the code with its caption. hidden: the sidebar shows it
// only where the speakers leave room (shell2/mount.js fitSupport).
export function paypalQrHTML({ hidden = false } = {}) {
  const caption = t('donate.scanWithPhone');
  return `
    <div class="donate-qr"${hidden ? ' hidden' : ''}>
      <svg class="donate-qr-code" viewBox="0 0 ${PAYPAL_QR_SIZE} ${PAYPAL_QR_SIZE}" role="img" aria-label="${escapeAttr(`PayPal: ${caption}`)}" shape-rendering="crispEdges"><path fill="#fff" d="M0 0h${PAYPAL_QR_SIZE}v${PAYPAL_QR_SIZE}H0z"/><path fill="#000" d="${PAYPAL_QR_PATH}"/></svg>
      <span class="donate-qr-text" aria-hidden="true"><b>PayPal</b> <span>${escapeHtml(caption)}</span></span>
    </div>
  `;
}
