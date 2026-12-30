import { useState, useEffect, useRef } from 'react';
import { useNavigate } from 'react-router-dom';
import { createReactBlockSpec } from '@blocknote/react';
import { FileText } from 'lucide-react';
import { useSpaceStore } from '../../stores/spaceStore';
import { isPendingRestore } from './blockClipboardState';
import { pagesApi, Page } from '../../api/pages';
import { removeBlocksEnhanced } from './blockHelpers';
import { getEditorPageContext } from './EditorPageContext';
import SubpageRow from './SubpageRow';

function findPageInTree(tree: Page[], pageId: string): Page | null {
  for (const page of tree) {
    if (page.id === pageId) return page;
    if (page.children) {
      const found = findPageInTree(page.children, pageId);
      if (found) return found;
    }
  }
  return null;
}

function SubpageComponent({ block, editor }: any) {
  const pageId = block.props.pageId || '';
  const navigate = useNavigate();
  const { currentSpace, pageTree } = useSpaceStore();
  const pageContext = getEditorPageContext(editor);
  const activeSpaceSlug = pageContext?.spaceSlug || currentSpace?.slug;
  const activePageTree = (pageContext?.pageTree || pageTree) as Page[];
  const activeCurrentPageId = pageContext?.currentPageId
    || window.location.pathname.match(/\/p\/([^/]+)$/)?.[1]
    || '';
  const [page, setPage] = useState<Page | null>(null);
  const [notFound, setNotFound] = useState(false);
  const [creating, setCreating] = useState(false);
  // 使用 useRef 作为 StrictMode 守卫：ref 更新是同步的，StrictMode 双重执行 effect 时能正确读到
  const creatingGuardRef = useRef(false);

  // Auto-create child page when pageId is empty (inserted from slash menu)
  useEffect(() => {
    if (pageId || creatingGuardRef.current) return;
    if (!activeSpaceSlug) return;
    if (!activeCurrentPageId) { setNotFound(true); return; }

    creatingGuardRef.current = true;
    setCreating(true);
    const createPage = pageContext?.createSubpage
      ? pageContext.createSubpage('未命名页面', activeCurrentPageId)
      : pagesApi.create(activeSpaceSlug, { title: '未命名页面', parent_id: activeCurrentPageId });
    createPage
      .then(async (newPage) => {
        editor.updateBlock(block.id, { type: 'subpage', props: { pageId: newPage.id } } as any);
        // Notify sidebar
        document.dispatchEvent(new CustomEvent('subpage-created', { detail: { pageId: newPage.id } }));
        if (pageContext?.refreshPageTree) {
          await pageContext.refreshPageTree();
        } else {
          await useSpaceStore.getState().refreshAll();
        }
      })
      .catch(() => {
        setNotFound(true);
        setCreating(false);
        creatingGuardRef.current = false;
      });
  }, [pageId, activeSpaceSlug, activeCurrentPageId, pageContext?.createSubpage, pageContext?.refreshPageTree]);

  useEffect(() => {
    if (!pageId) return;
    // Try pageTree first
    const found = findPageInTree(activePageTree, pageId);
    if (found) {
      setPage(found);
      setNotFound(false);
      return;
    }
    // If page is being restored (undo), skip API call — pageTree will update via refreshAll
    if (isPendingRestore(pageId)) return;
    // Fallback: fetch from API
    if (activeSpaceSlug) {
      let cancelled = false;
      const fetchPage = async (retries = 1) => {
        try {
          const p = await pagesApi.get(activeSpaceSlug, pageId);
          if (!cancelled) { setPage(p); setNotFound(false); }
        } catch {
          if (cancelled) return;
          if (retries > 0) {
            await new Promise(r => setTimeout(r, 500));
            fetchPage(retries - 1);
          } else {
            setNotFound(true);
          }
        }
      };
      fetchPage();
      return () => { cancelled = true; };
    }
  }, [pageId, activePageTree, activeSpaceSlug]);

  // Keyboard: Backspace/Delete removes the block when selected
  useEffect(() => {
    const handleKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Backspace' || e.key === 'Delete') {
        const selected = document.querySelector('.ProseMirror-selectednode');
        if (selected && selected.contains(document.activeElement)) {
          // Check if it's our block
          const ref = selected.querySelector('[data-content-type="subpage"]');
          if (ref && ref.getAttribute('data-page-id') === String(pageId)) {
            e.preventDefault();
            removeBlocksEnhanced(editor, [block]);
          }
        }
      }
    };
    document.addEventListener('keydown', handleKeyDown);
    return () => document.removeEventListener('keydown', handleKeyDown);
  }, [block, editor, pageId]);

  if (!pageId && creating) {
    return (
      <div className="py-1">
        <div className="flex items-center gap-2 px-3 py-1.5 rounded-md bg-notion-sidebarBg text-notion-textSecondary text-sm animate-pulse">
          <FileText className="w-4 h-4 flex-shrink-0" strokeWidth={1.7} />
          <span>创建子页面中...</span>
        </div>
      </div>
    );
  }

  if (notFound || !pageId) {
    return (
      <div className="py-1">
        <div className="flex items-center gap-2 px-3 py-1.5 rounded-md bg-notion-sidebarBg text-notion-textSecondary text-sm">
          <FileText className="w-4 h-4 flex-shrink-0" strokeWidth={1.7} />
          <span>子页面不存在或已删除</span>
        </div>
      </div>
    );
  }

  if (!page) {
    return (
      <div className="py-1">
        <div className="flex items-center gap-2 px-3 py-1.5 rounded-md bg-notion-sidebarBg text-notion-textSecondary text-sm animate-pulse">
          <FileText className="w-4 h-4 flex-shrink-0" strokeWidth={1.7} />
          <span>加载中...</span>
        </div>
      </div>
    );
  }

  const handleClick = () => {
    if (pageContext?.pagePath) navigate(pageContext.pagePath(page.id));
    else if (currentSpace?.slug) navigate(`/s/${currentSpace.slug}/p/${page.id}`);
  };

  return (
    <SubpageRow
      icon={page.icon}
      title={page.title}
      pageId={pageId}
      published={!!page.is_published}
      onClick={handleClick}
      titleText="点击打开页面"
    />
  );
}

export const SubpageBlockSpec = createReactBlockSpec(
  {
    type: 'subpage',
    propSchema: { pageId: { default: '' } },
    content: 'none',
  },
  { render: SubpageComponent },
);
