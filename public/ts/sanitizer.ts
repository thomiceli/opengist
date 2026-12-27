import DOMPurify from 'dompurify';

// Anyone can write a notebook, so all of its HTML and Markdown goes through here.
// The page also runs htmx and _hyperscript, which act on attributes of the markup
// they process (hx-*, data-hx-*, _, script, data-script). DOMPurify already drops hx-*.
const config = {
  ALLOW_DATA_ATTR: false,
  FORBID_ATTR: ['_', 'script', 'data-script'],
  // A stylesheet would apply to the whole page.
  FORBID_TAGS: ['style'],
  // DOMPurify's own list, and the images pasted into a Markdown cell.
  ALLOWED_URI_REGEXP: /^(?:(?:(?:f|ht)tps?|mailto|tel|callto|sms|cid|xmpp|matrix|attachment):|[^a-z]|[a-z+.-]+(?:[^a-z+.\-:]|$))/i,
};

// Takes the place of JupyterLab's class, which drops drawings and some colours.
// vite.config.js replaces it everywhere, because it weighs 235 kB.
export class Sanitizer {
  // Headings get their id in ipynb.ts, this would replace the one they have.
  allowNamedProperties = false;
  // JupyterLab would add links to printed text, after it was sanitized.
  getAutolink = () => false;
  sanitize = (html: string): string => DOMPurify.sanitize(html, config);
}

// Some HTML is only a script or an <iframe>, and nothing is left of it.
export function isBlank(html: string): boolean {
  const rest = DOMPurify.sanitize(html, { ...config, RETURN_DOM_FRAGMENT: true });
  return !rest.textContent!.trim() && !rest.querySelector('img, svg, video, audio, hr, input, [style*=background]');
}
