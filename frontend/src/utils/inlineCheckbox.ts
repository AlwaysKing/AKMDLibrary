const URL_TOKEN_CHAR_RE = /[A-Za-z0-9\-._~:/?#@!$&'*+,;=%()]/;
const PARTIAL_SCHEME_URL_RE = /^[a-z][a-z0-9+.-]+:\/{1,2}$/i;
const SCHEME_URL_RE = /^[a-z][a-z0-9+.-]+:\/\/.*$/i;
const SSH_URL_RE = /^[a-z0-9._-]+@[a-z0-9.-]+\.[a-z]{2,}:[^\s]*$/i;
const LOCAL_URL_RE = /^(?:localhost|\d{1,3}(?:\.\d{1,3}){3})(?::\d{1,5})?(?:[/?#].*)?$/i;
const DOMAIN_URL_RE = /^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+(?:com|cn|net|org|io|dev|app|co|gov|edu|ai|me|cc|info|xyz|top|site|online|tech|cloud|wiki|tv|biz|pro|local)(?::\d{1,5})?(?:[/?#].*)?$/i;

export function isSlashInsideUrl(textBeforeCursor: string): boolean {
  const text = String(textBeforeCursor || '');
  if (!text.endsWith('/')) return false;

  let start = text.length;
  while (start > 0 && URL_TOKEN_CHAR_RE.test(text[start - 1])) {
    start--;
  }
  const token = text.slice(start);
  if (!token || token === '/') return false;
  const normalizedToken = token.replace(/^\(+/, '');
  if (PARTIAL_SCHEME_URL_RE.test(normalizedToken) || SSH_URL_RE.test(normalizedToken)) return true;
  if (SCHEME_URL_RE.test(normalizedToken)) {
    let parenthesisDepth = 0;
    for (const char of normalizedToken) {
      if (char === '(') parenthesisDepth++;
      if (char === ')') parenthesisDepth--;
      if (parenthesisDepth < 0) return false;
    }
    return true;
  }

  const withoutProtocolSlash = normalizedToken.startsWith('//') ? normalizedToken.slice(2) : normalizedToken;
  return LOCAL_URL_RE.test(withoutProtocolSlash) || DOMAIN_URL_RE.test(withoutProtocolSlash);
}

export function parseInlineCheckboxTag(text: string, index: number): { checked: boolean; length: number } | null {
  const match = text.slice(index).match(/^<inline-checkbox\s+checked="(true|false)"\s*\/>/);
  if (!match) return null;
  return {
    checked: match[1] === 'true',
    length: match[0].length,
  };
}

export function serializeInlineCheckboxMarkdown(checked: boolean): string {
  return `<inline-checkbox checked="${checked ? 'true' : 'false'}" />`;
}
