import { FormEvent, useCallback, useEffect, useState } from 'react';
import { Link, useParams } from 'react-router-dom';
import {
  ArrowLeft,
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
import PublicContentRenderer from '../components/PublicPage/PublicContentRenderer';

function PublicPageShell({ children }: { children: React.ReactNode }) {
  return (
    <div className="h-full overflow-y-auto bg-[#f7f7f5] text-[#37352f]">
      <header className="border-b border-black/[0.06] bg-white/80 backdrop-blur">
        <div className="mx-auto flex h-12 max-w-5xl items-center gap-2 px-5 text-sm font-medium text-notion-text">
          <Globe2 className="h-4 w-4 text-notion-textSecondary" strokeWidth={1.8} />
          <span>AKMDLibrary 公开页面</span>
        </div>
      </header>
      <main className="mx-auto w-full max-w-4xl px-5 py-10 sm:px-8 sm:py-14">
        {children}
      </main>
    </div>
  );
}

function PublicPageLoading() {
  return (
    <PublicPageShell>
      <div className="flex items-center justify-center gap-2 py-24 text-sm text-notion-textSecondary">
        <Loader2 className="h-4 w-4 animate-spin" />
        正在加载公开页面
      </div>
    </PublicPageShell>
  );
}

function PublicPageMissing() {
  return (
    <PublicPageShell>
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
  const [loading, setLoading] = useState(true);
  const [notFound, setNotFound] = useState(false);
  const [password, setPassword] = useState('');
  const [unlocking, setUnlocking] = useState(false);
  const [unlockError, setUnlockError] = useState('');

  useEffect(() => {
    if (!page?.title) return;
    const previousTitle = document.title;
    document.title = `${page.title} - AKMDLibrary`;
    return () => {
      document.title = previousTitle;
    };
  }, [page?.title]);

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
  if (notFound || !info) return <PublicPageMissing />;

  if (!info.unlocked) {
    return (
      <PublicPageShell>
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
      <PublicPageShell>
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
  return (
    <PublicPageShell>
      <article className="overflow-hidden rounded-xl border border-black/[0.06] bg-white shadow-[0_1px_2px_rgba(15,15,15,0.04),0_8px_28px_rgba(15,15,15,0.04)]">
        {page.cover_url && (
          <div className="h-44 w-full overflow-hidden bg-[#efefed] sm:h-60">
            <img src={page.cover_url} alt="" className="h-full w-full object-cover" />
          </div>
        )}
        <div className="px-6 py-8 sm:px-12 sm:py-12">
          {!page.is_root && (
            <Link
              to={`/public/${accessKey}`}
              className="mb-7 inline-flex items-center gap-1.5 text-sm text-notion-textSecondary no-underline transition-colors hover:text-notion-text"
            >
              <ArrowLeft className="h-3.5 w-3.5" />
              返回公开页面首页
            </Link>
          )}
          <header className="mb-8">
            {page.icon && (
              iconIsImage
                ? <img src={page.icon} alt="" className="mb-4 h-12 w-12 object-contain" />
                : <div className="mb-3 text-5xl leading-none">{page.icon}</div>
            )}
            <h1 className="break-words text-3xl font-bold tracking-[-0.02em] text-notion-text sm:text-4xl">
              {page.title || '未命名页面'}
            </h1>
          </header>
          <PublicContentRenderer
            content={page.content}
            resetKey={`${accessKey}:${pageId || 'root'}:${page.title}`}
          />
        </div>
      </article>
      <footer className="py-8 text-center text-xs text-notion-textSecondary">
        此页面由 AKMDLibrary 独立公开分享
      </footer>
    </PublicPageShell>
  );
}
