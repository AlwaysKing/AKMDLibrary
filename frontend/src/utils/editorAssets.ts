export interface EditorAssetIdentity {
  spaceSlug: string;
  pageId: string;
}

export function resolveEditorAssetUrl(rawUrl: string | undefined, spaceSlug?: string, pageId?: string): string {
  const url = String(rawUrl || '').trim();
  if (!url) return '';
  if (
    url.startsWith('/api/') ||
    url.startsWith('http://') ||
    url.startsWith('https://') ||
    url.startsWith('blob:') ||
    url.startsWith('data:')
  ) {
    return url;
  }
  if (!spaceSlug || !pageId) return url;

  let assetPath = url;
  if (assetPath.startsWith('./_assets/')) {
    assetPath = assetPath.slice('./_assets/'.length);
  } else if (assetPath.startsWith('_assets/')) {
    assetPath = assetPath.slice('_assets/'.length);
  } else if (assetPath.startsWith('/_assets/')) {
    assetPath = assetPath.slice('/_assets/'.length);
  } else if (assetPath.startsWith('/')) {
    return assetPath;
  }

  return `/api/spaces/${spaceSlug}/pages/${pageId}/assets/${assetPath}`;
}

function inferAssetFilename(rawUrl: string, preferredName?: string): string {
  const name = String(preferredName || '').trim();
  if (name) return name;
  try {
    const parsed = new URL(rawUrl, window.location.origin);
    const filename = parsed.pathname.split('/').filter(Boolean).pop() || '';
    return decodeURIComponent(filename) || 'download';
  } catch {
    return 'download';
  }
}

export function downloadEditorAsset(rawUrl: string | undefined, preferredName: string | undefined, spaceSlug?: string, pageId?: string): boolean {
  const url = resolveEditorAssetUrl(rawUrl, spaceSlug, pageId);
  if (!url) return false;
  const isSameOrigin = (() => {
    if (url.startsWith('blob:') || url.startsWith('data:')) return true;
    try {
      return new URL(url, window.location.origin).origin === window.location.origin;
    } catch {
      return false;
    }
  })();

  const link = document.createElement('a');
  link.href = url;
  link.download = inferAssetFilename(String(rawUrl || ''), preferredName);
  if (!isSameOrigin) {
    link.target = '_blank';
    link.rel = 'noopener noreferrer';
  }
  document.body.appendChild(link);
  link.click();
  link.remove();
  return true;
}
