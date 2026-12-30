import { Settings, ChevronsLeft, Trash2, ArrowLeft, Users, Database, User, Image, ChevronDown, ChevronRight, Plus, LogOut, GitBranch, Search, FolderOpen, Bot } from 'lucide-react';
import { useNavigate, useLocation } from 'react-router-dom';
import SpaceSelector from '../Sidebar/SpaceSelector';
import PageTree from '../Sidebar/PageTree';
import PageTreeItem from '../Sidebar/PageTreeItem';
import SearchOverlay from '../Search/SearchOverlay';
import PersonalSpaceCard from '../Sidebar/PersonalSpaceCard';
import { useAuthStore } from '../../stores/authStore';
import { useSpaceStore } from '../../stores/spaceStore';
import { usePreferenceStore } from '../../stores/preferenceStore';
import { usePageStore } from '../../stores/pageStore';
import { useState, useRef, useEffect } from 'react';
import { gitApi, GitRepoState } from '../../api/git';

// 版本号：取编译时刻，格式 YYYY.MM.DD.xxxx（xxxx 为当天 0 点起的总分钟数）
const buildVersion = (() => {
  const d = new Date(__BUILD_TIME__);
  const pad = (n: number) => String(n).padStart(2, '0');
  const minutes = d.getHours() * 60 + d.getMinutes();
  return `${d.getFullYear()}.${pad(d.getMonth() + 1)}.${pad(d.getDate())}.${minutes}`;
})();

interface SidebarProps {
  collapsed: boolean;
  onToggle: () => void;
}

export default function Sidebar({ onToggle }: SidebarProps) {
  const navigate = useNavigate();
  const location = useLocation();
  const { user } = useAuthStore();
  const { currentSpace } = useSpaceStore();
  const createPage = usePageStore((state) => state.createPage);
  const isAdmin = location.pathname.startsWith('/admin');
  const isAdminRole = user?.role === 'admin';
  const adminTab = new URLSearchParams(location.search).get('tab') || (isAdminRole ? 'users' : 'profile');

  const { publishedPages, starredPages, recentPages } = useSpaceStore();
  // 区块折叠 / 最近/最爱区页面展开：从用户偏好派生（按用户、按空间持久化）
  const { getCollapsedSections, getQuickAccessExpandedIds, setCollapsedSections, setQuickAccessExpandedIds } = usePreferenceStore();
  const sectionsCollapsed = currentSpace ? getCollapsedSections(currentSpace.slug) : {};
  const sidebarExpandedIds = new Set(currentSpace ? getQuickAccessExpandedIds(currentSpace.slug) : []);
  const [showAllRecent, setShowAllRecent] = useState(false);
  const quickAccessGroups = [
    { title: '发布', key: 'published' },
    { title: '最近', key: 'recent' },
    { title: '最爱', key: 'starred' },
  ];
  const collapsedQuickAccessGroups = currentSpace
    ? quickAccessGroups.filter(item => sectionsCollapsed[item.key])
    : [];
  const [showUserMenu, setShowUserMenu] = useState(false);
  const userMenuRef = useRef<HTMLDivElement>(null);

  // Global search overlay (within current space). Toggled from a button
  // above 回收站.
  const [searchOpen, setSearchOpen] = useState(false);

  // Git state for the current space: only used to decide whether to show the
  // Git button and to badge it with pending change count. Poll every 5s; cheap
  // (single git status call server-side).
  // Guard on feature_flags.git: when the space has git disabled the backend
  // returns 403 from /git/state, so we must not poll at all — otherwise the
  // console floods with 403s and we'd never get useful state anyway. Treat the
  // feature as absent (clear state, no requests) exactly like the button.
  const [gitState, setGitState] = useState<GitRepoState | null>(null);
  const slugForGit = currentSpace?.slug;
  const gitEnabled = !!currentSpace?.feature_flags?.git;
  useEffect(() => {
    if (!slugForGit || !gitEnabled) {
      setGitState(null);
      return;
    }
    let cancelled = false;
    const tick = async () => {
      try {
        const s = await gitApi.state(slugForGit);
        if (!cancelled) setGitState(s);
      } catch {
        if (!cancelled) setGitState(null);
      }
    };
    tick();
    const id = setInterval(tick, 5000);
    return () => { cancelled = true; clearInterval(id); };
  }, [slugForGit, gitEnabled]);

  useEffect(() => {
    if (!showUserMenu) return;
    const handler = (e: MouseEvent) => {
      if (userMenuRef.current && !userMenuRef.current.contains(e.target as Node)) {
        setShowUserMenu(false);
      }
    };
    const timer = setTimeout(() => document.addEventListener('mousedown', handler), 0);
    return () => { clearTimeout(timer); document.removeEventListener('mousedown', handler); };
  }, [showUserMenu]);

  const handleAdminBack = () => {
    const slug = currentSpace?.slug || useSpaceStore.getState().spaces[0]?.slug;
    if (slug) {
      navigate(`/s/${slug}`);
    } else {
      navigate('/');
    }
  };

  // 管理面板侧边栏
  if (isAdmin) {
    return (
      <aside className="w-full bg-notion-sidebarBg h-full flex flex-col flex-shrink-0 select-none">
        <div className="px-3 py-3 flex items-center gap-2">
          <button
            onClick={handleAdminBack}
            className="p-1 hover:bg-notion-hover rounded transition-colors flex-shrink-0"
            title="返回"
          >
            <ArrowLeft size={16} className="text-notion-textSecondary" />
          </button>
          <span className="text-sm font-medium text-notion-text">设置</span>
        </div>
        <div className="border-t border-notion-border/60 mx-2" />
        <nav className="px-2 py-2 space-y-0.5">
          {/* 设置组 */}
          <p className="px-2 pt-1 pb-0.5 text-[11px] font-medium text-notion-sidebarSecHeader uppercase tracking-wider">设置</p>
          {isAdminRole && (
            <button
              onClick={() => navigate('/admin?tab=site')}
              className={`w-full flex items-center gap-2 px-2 py-1.5 rounded text-left text-sm transition-colors ${
                adminTab === 'site'
                  ? 'bg-notion-hover text-notion-text font-medium'
                  : 'text-notion-text hover:bg-notion-hover'
              }`}
            >
              <Settings className="w-4 h-4" />
              <span>站点设置</span>
            </button>
          )}
          <button
            onClick={() => navigate('/admin?tab=profile')}
            className={`w-full flex items-center gap-2 px-2 py-1.5 rounded text-left text-sm transition-colors ${
              adminTab === 'profile'
                ? 'bg-notion-hover text-notion-text font-medium'
                : 'text-notion-text hover:bg-notion-hover'
            }`}
          >
            <User className="w-4 h-4" />
            <span>个人设置</span>
          </button>

          {/* 管理组 */}
          <p className="px-2 pt-3 pb-0.5 text-[11px] font-medium text-notion-sidebarSecHeader uppercase tracking-wider">管理</p>
          {isAdminRole && (
            <>
              <button
                onClick={() => navigate('/admin?tab=users')}
                className={`w-full flex items-center gap-2 px-2 py-1.5 rounded text-left text-sm transition-colors ${
                  adminTab === 'users'
                    ? 'bg-notion-hover text-notion-text font-medium'
                    : 'text-notion-text hover:bg-notion-hover'
                }`}
              >
                <Users className="w-4 h-4" />
                <span>用户管理</span>
              </button>
              <button
                onClick={() => navigate('/admin?tab=spaces')}
                className={`w-full flex items-center gap-2 px-2 py-1.5 rounded text-left text-sm transition-colors ${
                  adminTab === 'spaces'
                    ? 'bg-notion-hover text-notion-text font-medium'
                    : 'text-notion-text hover:bg-notion-hover'
                }`}
              >
                <Database className="w-4 h-4" />
                <span>空间管理</span>
              </button>
              <button
                onClick={() => navigate('/admin?tab=claude')}
                className={`w-full flex items-center gap-2 px-2 py-1.5 rounded text-left text-sm transition-colors ${
                  adminTab === 'claude'
                    ? 'bg-notion-hover text-notion-text font-medium'
                    : 'text-notion-text hover:bg-notion-hover'
                }`}
              >
                <Bot className="w-4 h-4" />
                <span>Agent管理</span>
              </button>
            </>
          )}
          <button
            onClick={() => navigate('/admin?tab=resources')}
            className={`w-full flex items-center gap-2 px-2 py-1.5 rounded text-left text-sm transition-colors ${
              adminTab === 'resources'
                ? 'bg-notion-hover text-notion-text font-medium'
                : 'text-notion-text hover:bg-notion-hover'
            }`}
          >
            <Image className="w-4 h-4" />
            <span>资源管理</span>
          </button>
        </nav>
        <div className="mt-auto px-4 py-3 text-[11px] text-notion-sidebarSecHeader select-none">
          v{buildVersion}
        </div>
      </aside>
    );
  }

  const handleSidebarToggleExpand = (pageId: string, expanded: boolean) => {
    if (!currentSpace) return;
    const current = getQuickAccessExpandedIds(currentSpace.slug);
    const next = expanded
      ? [...current, pageId]
      : current.filter((id) => id !== pageId);
    setQuickAccessExpandedIds(currentSpace.slug, next);
  };

  const toggleSection = (key: string) => {
    if (!currentSpace) return;
    const current = getCollapsedSections(currentSpace.slug);
    setCollapsedSections(currentSpace.slug, { ...current, [key]: !current[key] });
  };

  const handleNewRootPage = async () => {
    if (!currentSpace) return;
    try {
      const newPage = await createPage(currentSpace.slug, '未命名页面');
      navigate(`/s/${currentSpace.slug}/p/${newPage.id}`);
    } catch (error) {
      console.error('Failed to create page:', error);
    }
  };

  const SectionHeader = ({ title, sectionKey, onAdd }: { title: string; sectionKey: string; onAdd?: () => void }) => (
    <div className="w-full flex items-center h-[30px] px-2 rounded-md hover:bg-notion-hover transition-colors group">
      <button
        onClick={() => toggleSection(sectionKey)}
        className="flex items-center flex-1 min-w-0"
      >
        <span className="text-xs font-medium leading-none text-notion-sidebarSecHeader">{title}</span>
        <span className="flex-shrink-0 ml-1 opacity-0 group-hover:opacity-100">
          {sectionsCollapsed[sectionKey] ? (
            <ChevronRight className="w-3 h-3 text-notion-sidebarSecHeader" />
          ) : (
            <ChevronDown className="w-3 h-3 text-notion-sidebarSecHeader" />
          )}
        </span>
      </button>
      {onAdd && (
        <button
          onClick={(e) => { e.stopPropagation(); onAdd(); }}
          className="flex items-center justify-center w-5 h-5 hover:bg-notion-border rounded transition-colors opacity-0 group-hover:opacity-100 flex-shrink-0"
          title="新建页面"
        >
          <Plus className="w-4 h-4 text-[#8e8b86]" />
        </button>
      )}
    </div>
  );

  return (
    <aside className="w-full bg-notion-sidebarBg h-full flex flex-col flex-shrink-0 select-none">
      {/* Space selector header */}
      <div className="px-2 flex items-center h-11 gap-1">
        <div className="relative" ref={userMenuRef}>
          <button
            onClick={() => setShowUserMenu(!showUserMenu)}
            className="w-7 h-7 flex items-center justify-center rounded hover:bg-notion-hover transition-colors text-lg"
            title="用户菜单"
          >
            {user?.avatar_url || '👤'}
          </button>
          {showUserMenu && (
            <div className="absolute top-full left-0 mt-1 bg-white border border-notion-border rounded-lg shadow-lg p-1 z-50 min-w-[160px]">
              <button
                onClick={() => { useAuthStore.getState().logout(); navigate('/login'); }}
                className="w-full flex items-center gap-2 px-3 py-1.5 rounded text-sm text-notion-text hover:bg-notion-hover transition-colors"
              >
                <LogOut className="w-4 h-4" />
                <span>退出登录</span>
              </button>
            </div>
          )}
        </div>
        <div className="flex-1 min-w-0">
          <SpaceSelector />
        </div>
        <button
          onClick={onToggle}
          className="p-1 hover:bg-notion-hover rounded transition-colors flex-shrink-0"
          title="Collapse sidebar"
        >
          <ChevronsLeft size={16} className="text-notion-textSecondary" />
        </button>
      </div>

      <PersonalSpaceCard />

      {/* 发布 / 最近 / 最爱 / 文档 */}
      <div className="flex-1 overflow-y-auto scrollbar-thin px-2 py-1">
        {collapsedQuickAccessGroups.length > 0 && (
          <div className="mb-3 flex h-[30px] items-center gap-0.5 px-1">
            {collapsedQuickAccessGroups.map((item, index) => (
              <span key={item.key} className="flex items-center gap-0.5">
                {index > 0 && <span className="px-0.5 text-xs text-notion-sidebarSecHeader">·</span>}
                <button
                  type="button"
                  onClick={() => toggleSection(item.key)}
                  className="rounded px-1 py-0.5 text-xs font-medium text-notion-sidebarSecHeader transition-colors hover:bg-notion-hover"
                >
                  {item.title}
                </button>
              </span>
            ))}
          </div>
        )}

        {/* 发布 */}
        {currentSpace && !sectionsCollapsed['published'] && (
          <div className="mb-3">
            <SectionHeader title="发布" sectionKey="published" />
            <div>
              {publishedPages.length === 0 ? (
                <div className="text-xs text-notion-textSecondary px-2 py-1.5">暂无公开页面</div>
              ) : (
                publishedPages.map(p => (
                  <PageTreeItem key={p.id} page={p} level={0} expandedPageIds={sidebarExpandedIds} onToggleExpand={handleSidebarToggleExpand} />
                ))
              )}
            </div>
          </div>
        )}

        {/* 最近 */}
        {currentSpace && !sectionsCollapsed['recent'] && (
          <div className="mb-3">
            <SectionHeader title="最近" sectionKey="recent" />
            <div>
              {recentPages.length === 0 ? (
                <div className="text-xs text-notion-textSecondary px-2 py-1.5">暂无最近访问</div>
              ) : (
                <>
                  {(showAllRecent ? recentPages.slice(0, 20) : recentPages.slice(0, 5)).map(p => (
                    <PageTreeItem key={p.id} page={p} level={0} expandedPageIds={sidebarExpandedIds} onToggleExpand={handleSidebarToggleExpand} />
                  ))}
                  {!showAllRecent && recentPages.length > 5 && (
                    <button
                      onClick={() => setShowAllRecent(true)}
                      className="w-full flex items-center h-[30px] rounded-md hover:bg-notion-hover transition-colors text-left"
                      style={{ paddingLeft: '16px', paddingRight: '8px' }}
                    >
                      <span className="flex items-center justify-center flex-shrink-0 mr-2" style={{ width: '22px', height: '18px' }}>
                        <span className="text-sm font-medium text-notion-textSecondary">…</span>
                      </span>
                      <span className="text-sm font-medium text-notion-textSecondary">显示更多</span>
                    </button>
                  )}
                </>
              )}
            </div>
          </div>
        )}

        {/* 最爱 */}
        {currentSpace && !sectionsCollapsed['starred'] && (
          <div className="mb-3">
            <SectionHeader title="最爱" sectionKey="starred" />
            <div>
              {starredPages.length === 0 ? (
                <div className="text-xs text-notion-textSecondary px-2 py-1.5">暂无收藏页面</div>
              ) : (
                starredPages.map(p => (
                  <PageTreeItem key={p.id} page={p} level={0} expandedPageIds={sidebarExpandedIds} onToggleExpand={handleSidebarToggleExpand} />
                ))
              )}
            </div>
          </div>
        )}

        {/* 文档 */}
        <div>
          <SectionHeader title="文档" sectionKey="docs" onAdd={handleNewRootPage} />
          {!sectionsCollapsed['docs'] && (
            <div>
              <PageTree />
            </div>
          )}
        </div>
      </div>

      {/* Bottom actions */}
      <div className="border-t border-notion-border/60">
        <div className="py-1">
          <button
            onClick={() => setSearchOpen(true)}
            disabled={!currentSpace}
            className="w-full flex items-center h-[30px] rounded-md hover:bg-notion-hover transition-colors text-left disabled:opacity-50 disabled:cursor-not-allowed"
            style={{ paddingLeft: '16px', paddingRight: '8px' }}
            title="搜索当前空间"
          >
            <span className="flex items-center justify-center flex-shrink-0 mr-2" style={{ width: '22px', height: '18px' }}>
              <Search className="w-[18px] h-[18px] text-[#91918e]" strokeWidth={1.7} />
            </span>
            <span className="text-sm font-medium text-notion-sidebarText">搜索</span>
          </button>
          <button
            onClick={() => {
              const filesPath = `/s/${currentSpace?.slug}/files`;
              navigate(location.pathname === filesPath ? `/s/${currentSpace?.slug}` : filesPath);
            }}
            disabled={!currentSpace}
            className={`w-full flex items-center h-[30px] rounded-md hover:bg-notion-hover transition-colors text-left disabled:opacity-50 disabled:cursor-not-allowed ${location.pathname === `/s/${currentSpace?.slug}/files` ? 'bg-notion-hover' : ''}`}
            style={{ paddingLeft: '16px', paddingRight: '8px' }}
            title="引用文件库"
          >
            <span className="flex items-center justify-center flex-shrink-0 mr-2" style={{ width: '22px', height: '18px' }}>
              <FolderOpen className="w-[18px] h-[18px] text-[#91918e]" strokeWidth={1.7} />
            </span>
            <span className="text-sm font-medium text-notion-sidebarText">引用文件库</span>
          </button>
          <button
            onClick={() => {
              const databasesPath = `/s/${currentSpace?.slug}/databases`;
              navigate(location.pathname === databasesPath ? `/s/${currentSpace?.slug}` : databasesPath);
            }}
            disabled={!currentSpace}
            className={`w-full flex items-center h-[30px] rounded-md hover:bg-notion-hover transition-colors text-left disabled:opacity-50 disabled:cursor-not-allowed ${location.pathname === `/s/${currentSpace?.slug}/databases` ? 'bg-notion-hover' : ''}`}
            style={{ paddingLeft: '16px', paddingRight: '8px' }}
            title="源数据管理"
          >
            <span className="flex items-center justify-center flex-shrink-0 mr-2" style={{ width: '22px', height: '18px' }}>
              <Database className="w-[18px] h-[18px] text-[#91918e]" strokeWidth={1.7} />
            </span>
            <span className="text-sm font-medium text-notion-sidebarText">源数据管理</span>
          </button>
          {currentSpace?.feature_flags?.git && gitState?.is_repo && (
            <button
              onClick={() => {
                // Toggle: if already on git page, return to space root.
                const gitPath = `/s/${currentSpace?.slug}/git`;
                navigate(location.pathname === gitPath ? `/s/${currentSpace?.slug}` : gitPath);
              }}
              className={`w-full flex items-center h-[30px] rounded-md hover:bg-notion-hover transition-colors text-left ${location.pathname === `/s/${currentSpace?.slug}/git` ? 'bg-notion-hover' : ''}`}
              style={{ paddingLeft: '16px', paddingRight: '8px' }}
              title={`分支: ${gitState.branch || '(detached)'}${gitState.has_remote ? ` | remote: ${gitState.remote}` : ''}`}
            >
              <span className="flex items-center justify-center flex-shrink-0 mr-2 relative" style={{ width: '22px', height: '18px' }}>
                <GitBranch className="w-[18px] h-[18px] text-[#91918e]" strokeWidth={1.7} />
                {gitState.dirty_count > 0 && (
                  <span className="absolute -top-1 -right-1 min-w-[14px] h-[14px] px-1 flex items-center justify-center text-[10px] font-medium bg-red-500 text-white rounded-full">
                    {gitState.dirty_count > 99 ? '99+' : gitState.dirty_count}
                  </span>
                )}
              </span>
              <span className="text-sm font-medium text-notion-sidebarText">Git 管理</span>
              {gitState.has_upstream && (gitState.ahead > 0 || gitState.behind > 0) && (
                <span className="ml-1 text-[11px] text-notion-sidebarText/60">
                  (↑{gitState.ahead}↓{gitState.behind})
                </span>
              )}
            </button>
          )}
          <button
            onClick={() => {
              // 回收站聚合当前团队空间与个人空间，不再绑定 /s/{slug} 路由。
              navigate(location.pathname === '/trash' ? `/${currentSpace ? `s/${currentSpace.slug}` : 'personal'}` : '/trash');
            }}
            className={`w-full flex items-center h-[30px] rounded-md hover:bg-notion-hover transition-colors text-left ${location.pathname === '/trash' ? 'bg-notion-hover' : ''}`}
            style={{ paddingLeft: '16px', paddingRight: '8px' }}
          >
            <span className="flex items-center justify-center flex-shrink-0 mr-2" style={{ width: '22px', height: '18px' }}>
              <Trash2 className="w-[18px] h-[18px] text-[#91918e]" strokeWidth={1.7} />
            </span>
            <span className="text-sm font-medium text-notion-sidebarText">回收站</span>
          </button>
          <button
            onClick={() => navigate('/admin?tab=profile')}
            className="w-full flex items-center h-[30px] rounded-md hover:bg-notion-hover transition-colors text-left"
            style={{ paddingLeft: '16px', paddingRight: '8px' }}
          >
            <span className="flex items-center justify-center flex-shrink-0 mr-2" style={{ width: '22px', height: '18px' }}>
              <Settings className="w-[18px] h-[18px] text-[#91918e]" strokeWidth={1.7} />
            </span>
            <span className="text-sm font-medium text-notion-sidebarText">设置</span>
          </button>
        </div>
      </div>

      {currentSpace && (
        <SearchOverlay
          open={searchOpen}
          onClose={() => setSearchOpen(false)}
          spaceSlug={currentSpace.slug}
        />
      )}
    </aside>
  );
}
