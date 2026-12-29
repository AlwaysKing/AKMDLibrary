import { useEffect, useState } from 'react';
import { createPortal } from 'react-dom';
import {
  Check,
  Copy,
  Globe2,
  KeyRound,
  Link2,
  Loader2,
  Lock,
  Users,
  X,
} from 'lucide-react';

import {
  type PublicPageSettings,
  publicationApi,
} from '../../api/publicPages';
import ToggleSwitch from '../ToggleSwitch';
import { showToast } from '../Toast';

interface PublicPageSettingsDialogProps {
  spaceSlug: string;
  pageId: string;
  pageTitle: string;
  onClose: () => void;
  onSettingsChange?: (settings: PublicPageSettings) => void;
}

export default function PublicPageSettingsDialog({
  spaceSlug,
  pageId,
  pageTitle,
  onClose,
  onSettingsChange,
}: PublicPageSettingsDialogProps) {
  const [settings, setSettings] = useState<PublicPageSettings | null>(null);
  const [loading, setLoading] = useState(true);
  const [togglingPublication, setTogglingPublication] = useState(false);
  const [togglingSubpages, setTogglingSubpages] = useState(false);
  const [savingPassword, setSavingPassword] = useState(false);
  const [allowSubpages, setAllowSubpages] = useState(false);
  const [passwordEditorOpen, setPasswordEditorOpen] = useState(false);
  const [password, setPassword] = useState('');
  const [error, setError] = useState('');
  const [copied, setCopied] = useState(false);
  const [reloadRequest, setReloadRequest] = useState(0);
  const busy = togglingPublication || togglingSubpages || savingPassword;

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    setError('');
    publicationApi.get(spaceSlug, pageId)
      .then((nextSettings) => {
        if (cancelled) return;
        setSettings(nextSettings);
        setAllowSubpages(nextSettings.allow_subpages);
      })
      .catch(() => {
        if (!cancelled) setError('公开页面设置加载失败，请稍后重试');
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [pageId, reloadRequest, spaceSlug]);

  useEffect(() => {
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape' && !busy) onClose();
    };
    window.addEventListener('keydown', handleKeyDown);
    return () => window.removeEventListener('keydown', handleKeyDown);
  }, [busy, onClose]);

  const published = !!settings?.published;
  const publicURL = settings?.url ? `${window.location.origin}${settings.url}` : '';

  const updateSettingsState = (nextSettings: PublicPageSettings) => {
    setSettings(nextSettings);
    setAllowSubpages(nextSettings.allow_subpages);
    onSettingsChange?.(nextSettings);
  };

  const handlePublicationToggle = async () => {
    if (!settings) return;
    setTogglingPublication(true);
    setError('');
    try {
      if (settings.published) {
        await publicationApi.unpublish(spaceSlug, pageId);
        const nextSettings: PublicPageSettings = {
          published: false,
          has_password: false,
          allow_subpages: false,
        };
        updateSettingsState(nextSettings);
        setPasswordEditorOpen(false);
        setPassword('');
        showToast('已取消公开发布');
        return;
      }

      const nextSettings = await publicationApi.update(spaceSlug, pageId, {
        allow_subpages: false,
      });
      updateSettingsState(nextSettings);
      showToast('页面已公开发布');
    } catch {
      setError(settings.published ? '取消发布失败，请稍后重试' : '发布失败，请稍后重试');
    } finally {
      setTogglingPublication(false);
    }
  };

  const handleSubpagesToggle = async () => {
    if (!settings?.published || togglingSubpages) return;
    const nextValue = !allowSubpages;
    setTogglingSubpages(true);
    setError('');
    try {
      const nextSettings = await publicationApi.update(spaceSlug, pageId, {
        allow_subpages: nextValue,
      });
      updateSettingsState(nextSettings);
      showToast(nextValue ? '已允许访问子页面' : '已禁止访问子页面');
    } catch {
      setError('子页面访问设置更新失败，请稍后重试');
    } finally {
      setTogglingSubpages(false);
    }
  };

  const handleSetPassword = async () => {
    if (!settings?.published || savingPassword) return;
    const passwordBytes = new TextEncoder().encode(password).length;
    if (passwordBytes < 4 || passwordBytes > 72) {
      setError('访问密码需为 4 到 72 字节');
      return;
    }

    setSavingPassword(true);
    setError('');
    try {
      const nextSettings = await publicationApi.update(spaceSlug, pageId, { password });
      updateSettingsState(nextSettings);
      setPasswordEditorOpen(false);
      setPassword('');
      showToast(settings.has_password ? '访问密码已修改' : '访问密码已设置');
    } catch {
      setError('访问密码设置失败，请稍后重试');
    } finally {
      setSavingPassword(false);
    }
  };

  const handlePasswordToggle = () => {
    if (!settings?.published || busy) return;
    if (settings.has_password) {
      void handleRemovePassword();
      return;
    }
    if (passwordEditorOpen) {
      setPasswordEditorOpen(false);
      setPassword('');
      setError('');
      return;
    }
    setPasswordEditorOpen(true);
    setPassword('');
    setError('');
  };

  const handleRemovePassword = async () => {
    if (!settings?.published || !settings.has_password || savingPassword) return;
    setSavingPassword(true);
    setError('');
    try {
      const nextSettings = await publicationApi.update(spaceSlug, pageId, {
        clear_password: true,
      });
      updateSettingsState(nextSettings);
      setPasswordEditorOpen(false);
      setPassword('');
      showToast('访问密码已移除');
    } catch {
      setError('访问密码移除失败，请稍后重试');
    } finally {
      setSavingPassword(false);
    }
  };

  const handleCopy = async () => {
    if (!publicURL) return;
    try {
      await navigator.clipboard.writeText(publicURL);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1600);
      showToast('公开地址已复制');
    } catch {
      showToast('复制失败，请手动复制地址');
    }
  };

  const dialog = (
    <div
      className="fixed inset-0 z-[300] flex items-center justify-center bg-black/25 p-4"
      onMouseDown={(event) => {
        if (event.target === event.currentTarget && !busy) onClose();
      }}
    >
      <div
        role="dialog"
        aria-modal="true"
        aria-labelledby="public-page-dialog-title"
        className="w-full max-w-lg overflow-hidden rounded-xl border border-notion-border bg-white shadow-2xl"
      >
        <div className="flex items-start justify-between border-b border-notion-border px-5 py-4">
          <div className="flex min-w-0 items-start gap-3">
            <div className="mt-0.5 flex h-9 w-9 shrink-0 items-center justify-center rounded-lg bg-blue-50 text-blue-600">
              <Globe2 className="h-5 w-5" />
            </div>
            <div className="min-w-0">
              <h2 id="public-page-dialog-title" className="text-base font-semibold text-notion-text">
                公开页面设置
              </h2>
              <p className="mt-0.5 truncate text-sm text-notion-textSecondary">{pageTitle}</p>
            </div>
          </div>
          <button
            type="button"
            onClick={onClose}
            disabled={busy}
            autoFocus
            className="rounded-md p-1 text-notion-textSecondary transition-colors hover:bg-notion-hover hover:text-notion-text disabled:opacity-40"
            aria-label="关闭"
          >
            <X className="h-4 w-4" />
          </button>
        </div>

        <div className="space-y-5 px-5 py-5">
          {loading ? (
            <div className="flex items-center justify-center gap-2 py-10 text-sm text-notion-textSecondary">
              <Loader2 className="h-4 w-4 animate-spin" />
              正在加载设置
            </div>
          ) : (
            <>
              <div className="rounded-lg border border-notion-border p-3">
                <div className="flex items-start gap-3">
                  <Globe2 className="mt-0.5 h-4 w-4 shrink-0 text-notion-textSecondary" />
                  <div className="min-w-0 flex-1">
                    <div className="flex items-center justify-between gap-3">
                      <div>
                        <div className="text-sm font-medium text-notion-text">公开发布</div>
                        <div className="mt-0.5 text-xs text-notion-textSecondary">
                          {published ? '关闭开关会立即取消发布并使旧地址失效' : '打开开关会立即生成新的公开地址'}
                        </div>
                      </div>
                      <button
                        type="button"
                        role="switch"
                        aria-checked={published}
                        aria-label={published ? '取消公开发布' : '公开发布'}
                        disabled={busy || !settings}
                        onClick={() => void handlePublicationToggle()}
                        className="shrink-0 disabled:cursor-wait disabled:opacity-60"
                      >
                        <ToggleSwitch checked={published} loading={togglingPublication} />
                      </button>
                    </div>
                  </div>
                </div>

                {published && publicURL && (
                  <div className="mt-3 rounded-lg border border-blue-100 bg-blue-50/60 p-3">
                    <div className="mb-2 flex items-center gap-2 text-xs font-medium text-blue-700">
                      <Link2 className="h-3.5 w-3.5" />
                      独立公开地址
                    </div>
                    <div className="flex items-center gap-2">
                      <div className="min-w-0 flex-1 truncate rounded-md border border-blue-100 bg-white px-2.5 py-2 font-mono text-xs text-notion-text">
                        {publicURL}
                      </div>
                      <button
                        type="button"
                        onClick={() => void handleCopy()}
                        className="flex shrink-0 items-center gap-1.5 rounded-md border border-blue-200 bg-white px-2.5 py-2 text-xs font-medium text-blue-700 transition-colors hover:bg-blue-50"
                      >
                        {copied ? <Check className="h-3.5 w-3.5" /> : <Copy className="h-3.5 w-3.5" />}
                        {copied ? '已复制' : '复制'}
                      </button>
                    </div>
                  </div>
                )}
              </div>

              <div className="space-y-3">
                <div className="flex items-start gap-3 rounded-lg border border-notion-border p-3">
                  <KeyRound className="mt-0.5 h-4 w-4 shrink-0 text-notion-textSecondary" />
                  <div className="min-w-0 flex-1">
                    <div className="flex items-center justify-between gap-3">
                      <div>
                        <div className="text-sm font-medium text-notion-text">访问密码保护</div>
                        <div className="mt-0.5 text-xs text-notion-textSecondary">
                          {!published
                            ? '发布后可单独设置访问密码'
                            : settings?.has_password
                              ? '已启用密码保护，关闭开关会立即移除'
                              : passwordEditorOpen
                                ? '设置并保存密码后启用保护'
                                : '当前未启用密码保护'}
                        </div>
                      </div>
                      <button
                        type="button"
                        role="switch"
                        aria-checked={!!settings?.has_password || passwordEditorOpen}
                        aria-label="启用访问密码保护"
                        aria-busy={savingPassword}
                        disabled={busy || !settings || !published}
                        onClick={handlePasswordToggle}
                        className="shrink-0 disabled:cursor-not-allowed disabled:opacity-40"
                      >
                        <ToggleSwitch
                          checked={!!settings?.has_password || passwordEditorOpen}
                          loading={savingPassword}
                        />
                      </button>
                    </div>
                    {passwordEditorOpen && published && (
                      <div className="mt-3 flex items-center gap-2">
                        <div className="relative min-w-0 flex-1">
                          <Lock className="pointer-events-none absolute left-2.5 top-2.5 h-4 w-4 text-notion-textSecondary" />
                          <input
                            type="password"
                            value={password}
                            autoComplete="new-password"
                            maxLength={72}
                            disabled={busy}
                            onChange={(event) => {
                              setPassword(event.target.value);
                              setError('');
                            }}
                            placeholder={settings?.has_password ? '输入新密码以替换' : '至少 4 个字符'}
                            className="w-full rounded-md border border-notion-border py-2 pl-9 pr-3 text-sm text-notion-text outline-none transition-colors focus:border-blue-400 focus:ring-2 focus:ring-blue-100 disabled:opacity-60"
                          />
                        </div>
                        {settings?.has_password && (
                          <button
                            type="button"
                            disabled={busy}
                            onClick={() => void handleRemovePassword()}
                            className="shrink-0 rounded-md px-2 py-2 text-xs text-red-600 transition-colors hover:bg-red-50 disabled:opacity-40"
                          >
                            {savingPassword ? '处理中…' : '移除密码'}
                          </button>
                        )}
                        <button
                          type="button"
                          disabled={busy || !password}
                          onClick={() => void handleSetPassword()}
                          className="flex shrink-0 items-center gap-1.5 rounded-md bg-notion-text px-2.5 py-2 text-xs font-medium text-white transition-colors hover:bg-gray-700 disabled:cursor-not-allowed disabled:opacity-40"
                        >
                          {savingPassword && <Loader2 className="h-3 w-3 animate-spin" />}
                          保存密码
                        </button>
                      </div>
                    )}
                  </div>
                </div>

                <div className="flex items-start gap-3 rounded-lg border border-notion-border p-3">
                  <Users className="mt-0.5 h-4 w-4 shrink-0 text-notion-textSecondary" />
                  <div className="min-w-0 flex-1">
                    <div className="flex items-center justify-between gap-3">
                      <div>
                        <div className="text-sm font-medium text-notion-text">允许访问子页面</div>
                        <div className="mt-0.5 text-xs leading-5 text-notion-textSecondary">
                          {!published
                            ? '发布后可调整子页面访问权限'
                            : allowSubpages
                              ? '当前页面下的所有后代页面可通过公开地址访问'
                              : '子页面块会由服务端替换为“此子页面未公开”，不返回页面地址或 ID'}
                        </div>
                      </div>
                      <button
                        type="button"
                        role="switch"
                        aria-checked={allowSubpages}
                        aria-label="允许访问子页面"
                        aria-busy={togglingSubpages}
                        disabled={busy || !settings || !published}
                        onClick={() => void handleSubpagesToggle()}
                        className="shrink-0 disabled:opacity-60"
                      >
                        <ToggleSwitch checked={allowSubpages} loading={togglingSubpages} />
                      </button>
                    </div>
                  </div>
                </div>
              </div>

              {error && (
                <div className="flex items-center justify-between gap-3 rounded-md bg-red-50 px-3 py-2 text-sm text-red-700">
                  <span>{error}</span>
                  {!settings && (
                    <button
                      type="button"
                      onClick={() => setReloadRequest((request) => request + 1)}
                      className="shrink-0 font-medium underline underline-offset-2"
                    >
                      重试
                    </button>
                  )}
                </div>
              )}
            </>
          )}
        </div>

        {!loading && (
          <div className="flex items-center justify-end gap-2 border-t border-notion-border bg-notion-sidebarBg/50 px-5 py-3">
            <button
              type="button"
              onClick={onClose}
              disabled={busy}
              className="rounded-md px-3 py-1.5 text-sm text-notion-textSecondary transition-colors hover:bg-notion-hover disabled:opacity-40"
            >
              关闭
            </button>
          </div>
        )}
      </div>
    </div>
  );

  return createPortal(dialog, document.body);
}
