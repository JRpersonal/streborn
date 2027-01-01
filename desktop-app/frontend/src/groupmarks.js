// groupmarks.js: how a group says which speaker leads it and that it is a
// permanent one, in the speaker picker and on the Multi-Room page. The words
// stand beside the drawing, which is hidden from screen readers.
import { CROWN_ICON, LOCK_ICON } from './glyphs.js';
import { t } from './i18n/index.js';
import { escapeAttr, escapeHtml } from './utils.js';

export const mainMarkHTML = () =>
  `<span class="box-group-master" title="${escapeAttr(t('multiroom.groupMasterTitle'))}">${CROWN_ICON} ${escapeHtml(t('multiroom.mainBadge'))}</span>`;

export const permanentBadgeHTML = () =>
  ` <span class="box-group-perm" title="${escapeAttr(t('speaker.permanentTitle'))}">${LOCK_ICON} ${escapeHtml(t('speaker.permanentBadge'))}</span>`;
