// The mini QR code inside the PayPal button (donate.js): most people are logged
// in to PayPal on their phone, not on the computer STR runs on. It is small on
// purpose, the phone's camera zooms in on it.
//
// The link never changes, so the code is a fixed drawing. In capitals and at the
// lowest error correction the link fits the smallest QR code there is (21
// modules), so each module is as large as the button allows. White with a quiet
// zone of two modules in every theme. desktop-app/donateqr_test.go proves that
// it encodes DONATE_URLS.paypal (donate.js) and prints the new path when that
// changes.
import './donateqr.css';

const PAYPAL_QR_PATH = 'M2 2h7v1h-7zM14 2h1v1h-1zM16 2h7v1h-7zM2 3h1v1h-1zM8 3h1v1h-1zM10 3h2v1h-2zM14 3h1v1h-1zM16 3h1v1h-1zM22 3h1v1h-1zM2 4h1v1h-1zM4 4h3v1h-3zM8 4h1v1h-1zM16 4h1v1h-1zM18 4h3v1h-3zM22 4h1v1h-1zM2 5h1v1h-1zM4 5h3v1h-3zM8 5h1v1h-1zM10 5h1v1h-1zM14 5h1v1h-1zM16 5h1v1h-1zM18 5h3v1h-3zM22 5h1v1h-1zM2 6h1v1h-1zM4 6h3v1h-3zM8 6h1v1h-1zM11 6h1v1h-1zM16 6h1v1h-1zM18 6h3v1h-3zM22 6h1v1h-1zM2 7h1v1h-1zM8 7h1v1h-1zM10 7h2v1h-2zM14 7h1v1h-1zM16 7h1v1h-1zM22 7h1v1h-1zM2 8h7v1h-7zM10 8h1v1h-1zM12 8h1v1h-1zM14 8h1v1h-1zM16 8h7v1h-7zM12 9h1v1h-1zM14 9h1v1h-1zM2 10h5v1h-5zM8 10h8v1h-8zM17 10h1v1h-1zM19 10h1v1h-1zM21 10h1v1h-1zM4 11h4v1h-4zM9 11h2v1h-2zM17 11h1v1h-1zM22 11h1v1h-1zM2 12h1v1h-1zM4 12h2v1h-2zM8 12h1v1h-1zM13 12h1v1h-1zM16 12h1v1h-1zM18 12h1v1h-1zM22 12h1v1h-1zM4 13h2v1h-2zM9 13h3v1h-3zM15 13h1v1h-1zM18 13h4v1h-4zM2 14h5v1h-5zM8 14h2v1h-2zM12 14h3v1h-3zM16 14h1v1h-1zM18 14h1v1h-1zM10 15h1v1h-1zM12 15h4v1h-4zM17 15h6v1h-6zM2 16h7v1h-7zM10 16h3v1h-3zM14 16h3v1h-3zM19 16h2v1h-2zM22 16h1v1h-1zM2 17h1v1h-1zM8 17h1v1h-1zM15 17h1v1h-1zM17 17h1v1h-1zM19 17h2v1h-2zM2 18h1v1h-1zM4 18h3v1h-3zM8 18h1v1h-1zM10 18h2v1h-2zM15 18h1v1h-1zM20 18h3v1h-3zM2 19h1v1h-1zM4 19h3v1h-3zM8 19h1v1h-1zM10 19h3v1h-3zM15 19h2v1h-2zM19 19h2v1h-2zM2 20h1v1h-1zM4 20h3v1h-3zM8 20h1v1h-1zM10 20h1v1h-1zM14 20h3v1h-3zM18 20h1v1h-1zM2 21h1v1h-1zM8 21h1v1h-1zM10 21h1v1h-1zM12 21h1v1h-1zM14 21h1v1h-1zM16 21h1v1h-1zM20 21h1v1h-1zM22 21h1v1h-1zM2 22h7v1h-7zM10 22h1v1h-1zM13 22h1v1h-1zM15 22h2v1h-2zM18 22h2v1h-2z';

export const PAYPAL_QR_SVG = `<svg class="donate-qr" viewBox="0 0 25 25" aria-hidden="true"><path fill="#fff" d="M0 0h25v25H0z"/><path fill="#000" shape-rendering="crispEdges" d="${PAYPAL_QR_PATH}"/></svg>`;
