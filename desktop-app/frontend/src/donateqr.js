// The mini QR code inside the PayPal button (donate.js): most people are logged
// in to PayPal on their phone, not on the computer STR runs on. It is small on
// purpose, the phone's camera zooms in on it.
//
// The link never changes, so the code is a fixed drawing. In capitals and at the
// lowest error correction the link fits the smallest QR code there is (21
// modules), so each module is as large as the button allows. PayPal's dark blue
// straight on the button's yellow, which is also the quiet zone around the code.
// desktop-app/donateqr_test.go proves that it encodes DONATE_URLS.paypal
// (donate.js) and prints the new path when that changes.
import './donateqr.css';

const PAYPAL_QR_PATH = 'M0 0h7v1h-7zM12 0h1v1h-1zM14 0h7v1h-7zM0 1h1v1h-1zM6 1h1v1h-1zM8 1h2v1h-2zM12 1h1v1h-1zM14 1h1v1h-1zM20 1h1v1h-1zM0 2h1v1h-1zM2 2h3v1h-3zM6 2h1v1h-1zM14 2h1v1h-1zM16 2h3v1h-3zM20 2h1v1h-1zM0 3h1v1h-1zM2 3h3v1h-3zM6 3h1v1h-1zM8 3h1v1h-1zM12 3h1v1h-1zM14 3h1v1h-1zM16 3h3v1h-3zM20 3h1v1h-1zM0 4h1v1h-1zM2 4h3v1h-3zM6 4h1v1h-1zM9 4h1v1h-1zM14 4h1v1h-1zM16 4h3v1h-3zM20 4h1v1h-1zM0 5h1v1h-1zM6 5h1v1h-1zM8 5h2v1h-2zM12 5h1v1h-1zM14 5h1v1h-1zM20 5h1v1h-1zM0 6h7v1h-7zM8 6h1v1h-1zM10 6h1v1h-1zM12 6h1v1h-1zM14 6h7v1h-7zM10 7h1v1h-1zM12 7h1v1h-1zM0 8h5v1h-5zM6 8h8v1h-8zM15 8h1v1h-1zM17 8h1v1h-1zM19 8h1v1h-1zM2 9h4v1h-4zM7 9h2v1h-2zM15 9h1v1h-1zM20 9h1v1h-1zM0 10h1v1h-1zM2 10h2v1h-2zM6 10h1v1h-1zM11 10h1v1h-1zM14 10h1v1h-1zM16 10h1v1h-1zM20 10h1v1h-1zM2 11h2v1h-2zM7 11h3v1h-3zM13 11h1v1h-1zM16 11h4v1h-4zM0 12h5v1h-5zM6 12h2v1h-2zM10 12h3v1h-3zM14 12h1v1h-1zM16 12h1v1h-1zM8 13h1v1h-1zM10 13h4v1h-4zM15 13h6v1h-6zM0 14h7v1h-7zM8 14h3v1h-3zM12 14h3v1h-3zM17 14h2v1h-2zM20 14h1v1h-1zM0 15h1v1h-1zM6 15h1v1h-1zM13 15h1v1h-1zM15 15h1v1h-1zM17 15h2v1h-2zM0 16h1v1h-1zM2 16h3v1h-3zM6 16h1v1h-1zM8 16h2v1h-2zM13 16h1v1h-1zM18 16h3v1h-3zM0 17h1v1h-1zM2 17h3v1h-3zM6 17h1v1h-1zM8 17h3v1h-3zM13 17h2v1h-2zM17 17h2v1h-2zM0 18h1v1h-1zM2 18h3v1h-3zM6 18h1v1h-1zM8 18h1v1h-1zM12 18h3v1h-3zM16 18h1v1h-1zM0 19h1v1h-1zM6 19h1v1h-1zM8 19h1v1h-1zM10 19h1v1h-1zM12 19h1v1h-1zM14 19h1v1h-1zM18 19h1v1h-1zM20 19h1v1h-1zM0 20h7v1h-7zM8 20h1v1h-1zM11 20h1v1h-1zM13 20h2v1h-2zM16 20h2v1h-2z';

export const PAYPAL_QR_SVG = `<svg class="donate-qr" viewBox="0 0 21 21" aria-hidden="true"><path fill="#003087" shape-rendering="crispEdges" d="${PAYPAL_QR_PATH}"/></svg>`;
