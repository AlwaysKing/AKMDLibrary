import { FormEvent, useCallback, useEffect, useState } from 'react';
import { Link, useParams } from 'react-router-dom';
import {
  FileText,
  Globe2,
  Loader2,
  Lock,
  RefreshCw,
} from 'lucide-react';

import {
  PublicPageApiError,
  PublicPageInfo,
  PublicPageView,
  publicPagesApi,
} from '../api/publicPages';
import { SiteSettings, siteSettingsApi } from '../api/siteSettings';
import PublicContentRenderer from '../components/PublicPage/PublicContentRenderer';

const DEFAULT_SITE_NAME = 'MD Library';

function PublicPageShell({
  children,
  fullWidth = false,
  accessKey,
  breadcrumb = [],
  siteSettings,
}: {
  children: React.ReactNode;
  fullWidth?: boolean;
  accessKey?: string;
  breadcrumb?: PublicPageView['breadcrumb'];
  siteSettings: SiteSettings;
}) {
  const hasBreadcrumb = !!accessKey && breadcrumb.length > 0;
  const siteName = siteSettings.site_name || DEFAULT_SITE_NAME;
  const publicPath = (pageId: string, index: number) => (
    index === 0
      ? `/public/${accessKey}`
      : `/public/${accessKey}/${encodeURIComponent(pageId)}`
  );
  const siteBrand = (
    <span className="flex shrink-0 items-center gap-1.5 px-1.5 py-0.5 text-notion-textSecondary">
      {siteSettings.logo ? (
        <img src={siteSettings.logo} alt="" className="h-5 w-5 shrink-0 object-contain" />
      ) : (
        <Globe2 className="h-4 w-4 shrink-0" strokeWidth={1.8} />
      )}
      {siteName}
    </span>
  );

  return (
    <div className="h-full overflow-y-auto bg-notion-bg text-notion-text">
      <header className="sticky top-0 z-20 h-11 border-b border-notion-border bg-notion-bg/95 backdrop-blur">
        <div className="flex h-full items-center gap-2 px-4 text-sm text-notion-textSecondary">
          {hasBreadcrumb ? (
            <>
              <nav aria-label="公开页面路径" className="flex min-w-0 items-center gap-1">
                {siteBrand}
                {breadcrumb.map((item, index) => (
                  <span key={item.id} className="flex min-w-0 items-center gap-1">
                    <span className="shrink-0 text-notion-border" aria-hidden="true">/</span>
                    {index === breadcrumb.length - 1 ? (
                      <span className="max-w-[240px] truncate px-1 text-notion-text" aria-current="page">
                        {item.title || '未命名页面'}
                      </span>
                    ) : (
                      <Link
                        to={publicPath(item.id, index)}
                        className="max-w-[180px] truncate rounded px-1.5 py-0.5 text-notion-textSecondary no-underline transition-colors hover:bg-notion-hover hover:text-notion-text"
                      >
                        {item.title || '未命名页面'}
                      </Link>
                    )}
                  </span>
                ))}
              </nav>
            </>
          ) : (
            <>
              {siteBrand}
              <span className="text-notion-border">/</span>
              <span>公开页面</span>
            </>
          )}
        </div>
      </header>
      <main className={fullWidth ? 'w-full' : 'mx-auto w-full max-w-4xl px-5 py-10 sm:px-8 sm:py-14'}>
        {children}
      </main>
    </div>
  );
}

function PublicPageLoading() {
  return (
    <div className="h-full overflow-y-auto bg-notion-bg text-notion-text">
      <div className="h-11 border-b border-notion-border" aria-hidden="true" />
      <div className="flex items-center justify-center gap-2 py-24 text-sm text-notion-textSecondary">
        <Loader2 className="h-4 w-4 animate-spin" />
        正在加载公开页面
      </div>
    </div>
  );
}

function PublicPageMissing({ siteSettings }: { siteSettings: SiteSettings }) {
  return (
    <PublicPageShell siteSettings={siteSettings}>
      <div className="flex flex-col items-center py-20 text-center">
        <div className="mb-4 flex h-12 w-12 items-center justify-center rounded-full bg-white text-notion-textSecondary shadow-sm">
          <FileText className="h-5 w-5" />
        </div>
        <h1 className="text-xl font-semibold text-notion-text">公开页面不存在</h1>
        <p className="mt-2 text-sm text-notion-textSecondary">页面未发布、已取消发布，或当前地址不可访问。</p>
      </div>
    </PublicPageShell>
  );
}

export default function PublicPagePage() {
  const { accessKey = '', pageId } = useParams<{
    accessKey: string;
    pageId?: string;
  }>();
  const [info, setInfo] = useState<PublicPageInfo | null>(null);
  const [page, setPage] = useState<PublicPageView | null>(null);
  const [siteSettings, setSiteSettings] = useState<SiteSettings>({});
  const [loading, setLoading] = useState(true);
  const [notFound, setNotFound] = useState(false);
  const [password, setPassword] = useState('');
  const [unlocking, setUnlocking] = useState(false);
  const [unlockError, setUnlockError] = useState('');
  const siteName = siteSettings.site_name || DEFAULT_SITE_NAME;

  useEffect(() => {
    let cancelled = false;
    siteSettingsApi.get()
      .then((settings) => {
        if (!cancelled) setSiteSettings(settings);
      })
      .catch(() => {});
    return () => {
      cancelled = true;
    };
  }, []);

  useEffect(() => {
    if (!page?.title) return;
    const previousTitle = document.title;
    document.title = `${page.title} - ${siteName}`;
    return () => {
      document.title = previousTitle;
    };
  }, [page?.title, siteName]);

  const loadContent = useCallback(async (signal?: AbortSignal) => {
    const content = await publicPagesApi.getContent(accessKey, pageId);
    if (signal?.aborted) return;
    setPage(content);
    setNotFound(false);
  }, [accessKey, pageId]);

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    setNotFound(false);
    setPage(null);
    setUnlockError('');

    publicPagesApi.getInfo(accessKey)
      .then(async (nextInfo) => {
        if (cancelled) return;
        setInfo(nextInfo);
        if (!nextInfo.unlocked) return;
        try {
          const content = await publicPagesApi.getContent(accessKey, pageId);
          if (cancelled) return;
          setPage(content);
        } catch (error) {
          if (cancelled) return;
          if (error instanceof PublicPageApiError && error.status === 401) {
            setInfo((current) => current ? { ...current, unlocked: false } : current);
          } else {
            setNotFound(true);
          }
        }
      })
      .catch((error) => {
        if (cancelled) return;
        if (error instanceof PublicPageApiError && error.status === 404) {
          setNotFound(true);
        } else {
          setNotFound(true);
        }
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });

    return () => {
      cancelled = true;
    };
  }, [accessKey, pageId]);

  const handleUnlock = async (event: FormEvent) => {
    event.preventDefault();
    if (!password) {
      setUnlockError('请输入访问密码');
      return;
    }
    setUnlocking(true);
    setUnlockError('');
    try {
      await publicPagesApi.unlock(accessKey, password);
      setInfo((current) => current ? { ...current, unlocked: true } : current);
      setPassword('');
      setLoading(true);
      await loadContent();
    } catch (error) {
      if (error instanceof PublicPageApiError) {
        if (error.code === 'too_many_attempts') {
          setUnlockError('尝试次数过多，请稍后再试');
        } else if (error.code === 'not_found') {
          setNotFound(true);
        } else {
          setUnlockError('密码不正确');
        }
      } else {
        setUnlockError('验证失败，请稍后重试');
      }
    } finally {
      setLoading(false);
      setUnlocking(false);
    }
  };

  if (loading) return <PublicPageLoading />;
  if (notFound || !info) return <PublicPageMissing siteSettings={siteSettings} />;

  if (!info.unlocked) {
    return (
      <PublicPageShell siteSettings={siteSettings}>
        <div className="mx-auto max-w-md rounded-2xl border border-notion-border bg-white p-7 shadow-sm">
          <div className="flex h-11 w-11 items-center justify-center rounded-xl bg-[#f1f1ef] text-notion-text">
            <Lock className="h-5 w-5" />
          </div>
          <h1 className="mt-5 text-xl font-semibold text-notion-text">此页面受密码保护</h1>
          <p className="mt-1.5 text-sm leading-6 text-notion-textSecondary">
            输入发布者设置的访问密码后继续查看。
          </p>
          <form onSubmit={(event) => void handleUnlock(event)} className="mt-6">
            <label htmlFor="public-page-password" className="text-sm font-medium text-notion-text">
              访问密码
            </label>
            <input
              id="public-page-password"
              type="password"
              value={password}
              autoFocus
              autoComplete="current-password"
              onChange={(event) => {
                setPassword(event.target.value);
                setUnlockError('');
              }}
              className="mt-2 w-full rounded-lg border border-notion-border px-3 py-2.5 text-sm outline-none transition-colors focus:border-blue-400 focus:ring-2 focus:ring-blue-100"
            />
            {unlockError && <div className="mt-2 text-sm text-red-600">{unlockError}</div>}
            <button
              type="submit"
              disabled={unlocking || !password}
              className="mt-4 flex w-full items-center justify-center gap-2 rounded-lg bg-notion-text px-4 py-2.5 text-sm font-medium text-white transition-colors hover:bg-gray-700 disabled:cursor-not-allowed disabled:opacity-40"
            >
              {unlocking && <Loader2 className="h-4 w-4 animate-spin" />}
              验证并查看
            </button>
          </form>
        </div>
      </PublicPageShell>
    );
  }

  if (!page) {
    return (
      <PublicPageShell siteSettings={siteSettings}>
        <div className="flex flex-col items-center py-16 text-center">
          <p className="text-sm text-notion-textSecondary">页面内容未能加载。</p>
          <button
            type="button"
            onClick={() => {
              setLoading(true);
              void loadContent().catch(() => setNotFound(true)).finally(() => setLoading(false));
            }}
            className="mt-4 flex items-center gap-2 rounded-md border border-notion-border bg-white px-3 py-2 text-sm text-notion-text hover:bg-notion-hover"
          >
            <RefreshCw className="h-4 w-4" />
            重新加载
          </button>
        </div>
      </PublicPageShell>
    );
  }

  const iconIsImage = !!page.icon && (page.icon.startsWith('/') || page.icon.startsWith('http'));
  const showCover = !!page.cover_url;
  const iconSize = page.icon_large && iconIsImage ? 125 : 78;
  const isFullPage = page.full_page === true;
  return (
    <PublicPageShell
      fullWidth
      accessKey={accessKey}
      breadcrumb={page.breadcrumb}
      siteSettings={siteSettings}
    >
      <article className="min-h-full bg-notion-bg">
        {showCover && (
          <div className="h-[28vh] min-h-[160px] max-h-[280px] w-full overflow-hidden bg-[#efefed]">
            <img
              src={page.cover_url}
              alt=""
              className="h-full w-full object-cover"
              style={{ objectPosition: `center ${page.cover_offset}%` }}
            />
          </div>
        )}
        <div
          className={`w-full px-6 pb-32 sm:px-12 lg:px-24 ${showCover ? '' : page.icon ? (page.icon_large ? 'pt-[125px]' : 'pt-[96px]') : 'pt-[64px]'}`}
          style={isFullPage ? undefined : { maxWidth: '912px', marginLeft: 'auto', marginRight: 'auto' }}
          data-full-page={isFullPage}
        >
          {page.icon && (
            <div className={showCover ? `relative ml-2 ${page.icon_large ? '-mt-[72px]' : '-mt-[42px]'}` : 'ml-2'}>
              {iconIsImage ? (
                <img
                  src={page.icon}
                  alt=""
                  className="rounded-lg"
                  style={{
                    width: `${iconSize}px`,
                    height: `${iconSize}px`,
                    objectFit: page.icon_large ? 'cover' : 'contain',
                  }}
                />
              ) : (
                <div className="text-[78px] leading-none">{page.icon}</div>
              )}
              <div className="h-10" />
            </div>
          )}

          <h1 className="break-words px-2 text-[40px] font-bold leading-[1.2] text-notion-text">
              {page.title || '未命名页面'}
          </h1>

          <div className="mt-4 px-2">
            <PublicContentRenderer
              content={page.content}
              resetKey={`${accessKey}:${pageId || 'root'}:${page.title}`}
              databases={page.databases}
            />
          </div>
        </div>
      </article>
      <footer className="border-t border-notion-border py-8 text-center text-xs text-notion-textSecondary">
        此页面由 {siteName} 独立公开分享
      </footer>
    </PublicPageShell>
  );
}
