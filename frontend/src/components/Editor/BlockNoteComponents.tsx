/**
 * Custom UI component implementations for BlockNote.
 * These replace the Mantine/ShadCN components, giving us full control
 * over styling for pixel-perfect Notion replication.
 */
import React, {
  createContext,
  forwardRef,
  useContext,
  useState,
  useCallback,
  useRef,
  useEffect,
  useLayoutEffect,
  useMemo,
  ReactNode,
} from 'react';
import { createPortal } from 'react-dom';
import { useBlockNoteEditor, useExtensionState } from '@blocknote/react';
import { TableHandlesExtension } from '@blocknote/core/extensions';
import { showToast } from '../Toast';
import { removeBlocksEnhanced } from './blockHelpers';
import { setBlockDragData, isDragHandled, clearBlockDragData, getBlockDragData, syncSubpageOrderToBackend } from './blockDragState';
import PageIcon from './PageIcon';
import { parseDatabaseMarkdown } from './database/viewConfig';
import { personalApi } from '../../api/personal';
import { saveSpaceFileAs } from '../../api/files';
import { usePersonalStore } from '../../stores/personalStore';
import { getEditorAssetIdentity, getEditorPageContext } from './EditorPageContext';
import { moveToggleState } from './toggleStateStore';
import { downloadEditorAsset } from '../../utils/editorAssets';

// ==================== Menu Context ====================
interface MenuContextValue {
  isOpen: boolean;
  setOpen: (open: boolean) => void;
  position?: string;
}

const MenuContext = createContext<MenuContextValue>({
  isOpen: false,
  setOpen: () => {},
});

// ==================== Popover Context ====================
interface PopoverContextValue {
  isOpen: boolean;
  setOpen: (open: boolean) => void;
}

const PopoverContext = createContext<PopoverContextValue>({
  isOpen: false,
  setOpen: () => {},
});

// ==================== SideMenu ====================
const SideMenuRoot: React.FC<{ className?: string; children?: ReactNode; [key: string]: any }> = (props) => {
  const { className, children, ...rest } = props;
  return (
    <div className={className} {...rest}>
      {children}
    </div>
  );
};

// 动态样式表管理：用于 block 选中高亮，避免 ProseMirror 重渲染覆盖 DOM class
let blockSelectionStyleEl: HTMLStyleElement | null = null;
let currentSelectedIds: string[] = [];
let dragMenuOpen = false;
let syntheticDragHandleTarget: {
  blockId: string;
  rect: { left: number; right: number; top: number; bottom: number; width: number; height: number };
} | null = null;

export function isDragMenuOpen(): boolean {
  return dragMenuOpen;
}

export function getSelectedBlockIds(): string[] {
  return [...currentSelectedIds];
}

export function setSyntheticDragHandleTarget(
  blockId: string,
  rect: { left: number; right: number; top: number; bottom: number; width: number; height: number }
) {
  syntheticDragHandleTarget = { blockId, rect };
}

function setBlockSelection(blockIds: string[] | null) {
  const normalizedBlockIds = normalizeSelectedBlockIds(blockIds || []);
  currentSelectedIds = normalizedBlockIds;
  if (!blockSelectionStyleEl) {
    blockSelectionStyleEl = document.createElement('style');
    blockSelectionStyleEl.id = 'block-selection-style';
    document.head.appendChild(blockSelectionStyleEl);
  }
  if (normalizedBlockIds.length > 0) {
    const rules = normalizedBlockIds.map(id => `
      .bn-block-outer:has(> [data-id="${id}"]) {
        position: relative;
      }
      .bn-block-outer:has(> [data-id="${id}"]):not(:has(> [data-id="${id}"] [data-content-type="table"])):not(:has(> [data-id="${id}"] [data-content-type="image"])):not(:has(> [data-id="${id}"] [data-content-type="video"]))::after {
        content: '';
        position: absolute;
        inset: 2px 2px;
        background: rgba(35, 131, 226, 0.14);
        border-radius: 4px;
        pointer-events: none;
      }
      .bn-block-outer:has(> [data-id="${id}"] > .react-renderer.node-syncedBlockSource) > [data-id="${id}"]::after,
      .bn-block-outer:has(> [data-id="${id}"] > .react-renderer.node-syncedBlockMirror) > [data-id="${id}"]::after {
        opacity: 1;
      }
      .bn-block-outer:has(> [data-id="${id}"] [data-content-type="image"]) [data-content-type="image"] .bn-file-block-content-wrapper::after,
      .bn-block-outer:has(> [data-id="${id}"] [data-content-type="video"]) [data-content-type="video"] .bn-file-block-content-wrapper::after {
        content: '' !important;
        position: absolute !important;
        inset: -6px !important;
        background: rgba(35, 131, 226, 0.14) !important;
        border-radius: 4px !important;
        pointer-events: none !important;
      }
      .bn-block-outer:has(> [data-id="${id}"] [data-content-type="table"]) > [data-id="${id}"] [data-content-type="table"] .tableWrapper-inner {
        position: relative;
      }
      .bn-block-outer:has(> [data-id="${id}"] [data-content-type="table"]) > [data-id="${id}"] [data-content-type="table"] .tableWrapper-inner::after {
        content: '';
        position: absolute;
        inset: 2px;
        background: rgba(35, 131, 226, 0.14);
        border-radius: 0;
        pointer-events: none;
        z-index: 1;
      }
      .bn-block-outer:has(> [data-id="${id}"] [data-content-type="table"]) > [data-id="${id}"] [data-content-type="table"] .tableWrapper-inner > table {
        position: relative;
        z-index: 0;
      }
    `).join('\n');
    blockSelectionStyleEl.textContent = rules;
  } else {
    blockSelectionStyleEl.textContent = '';
  }
  // Notify listeners (e.g. ColumnListBlock) immediately
  document.dispatchEvent(new CustomEvent('block-selection-change'));
}

export { setBlockSelection };

export function clearBlockSelection() {
  setBlockSelection(null);
}

export function normalizeSelectedBlockIds(blockIds: string[]): string[] {
  const result = Array.from(new Set(blockIds));

  const getOuter = (id: string): Element | null => {
    return document.querySelector(`.bn-block[data-id="${CSS.escape(id)}"]`)?.closest('.bn-block-outer') || null;
  };

  const getDirectId = (outer: Element | null): string | null => {
    return outer?.querySelector(':scope > .bn-block[data-id]')?.getAttribute('data-id') || null;
  };

  const getParentGroup = (outer: Element | null): Element | null => {
    return outer?.parentElement?.classList.contains('bn-block-group') ? outer.parentElement : null;
  };

  const getParentOuter = (outer: Element | null): Element | null => {
    return outer?.parentElement?.closest('.bn-block-outer') || null;
  };

  const getDescendantIds = (outer: Element): string[] => {
    return Array.from(outer.querySelectorAll(':scope > .bn-block > .bn-block-group .bn-block-outer'))
      .map((childOuter) => getDirectId(childOuter))
      .filter((id): id is string => !!id);
  };

  const getDepth = (outer: Element): number => {
    let depth = 0;
    let el = outer.parentElement;
    while (el) {
      if (el.classList?.contains('bn-block-outer')) depth++;
      el = el.parentElement;
    }
    return depth;
  };

  const selectedSnapshot = [...result];
  for (const selectedId of selectedSnapshot) {
    const selectedOuter = getOuter(selectedId);
    const parentOuter = getParentOuter(selectedOuter);
    const parentId = getDirectId(parentOuter);
    if (!selectedOuter || !parentOuter || !parentId || result.includes(parentId)) continue;

    const parentGroup = getParentGroup(parentOuter);
    const hasSelectedParentSibling = !!parentGroup && result.some((candidateId) => {
      if (candidateId === selectedId || candidateId === parentId) return false;
      const candidateOuter = getOuter(candidateId);
      return getParentGroup(candidateOuter) === parentGroup;
    });

    if (hasSelectedParentSibling) {
      result.push(parentId);
    }
  }

  const parentEntries = result
    .map((id) => {
      const outer = getOuter(id);
      if (!outer) return null;
      const descendantIds = getDescendantIds(outer).filter((descendantId) => result.includes(descendantId));
      if (descendantIds.length === 0) return null;
      return { id, outer, descendantIds, depth: getDepth(outer) };
    })
    .filter((entry): entry is { id: string; outer: Element; descendantIds: string[]; depth: number } => !!entry)
    .sort((a, b) => a.depth - b.depth);

  for (const { id, descendantIds } of parentEntries) {
    if (!result.includes(id)) continue;

    for (const descendantId of descendantIds) {
      const idx = result.indexOf(descendantId);
      if (idx >= 0) result.splice(idx, 1);
    }
  }

  return result;
}

function getBlockIdFromOuter(blockOuter: Element | null): string | null {
  if (!blockOuter) return null;
  const blockContainer = blockOuter.querySelector(':scope > [data-node-type="blockContainer"]') ||
    blockOuter.querySelector(':scope > .bn-block') ||
    blockOuter.querySelector('[data-node-type="blockContainer"]') ||
    blockOuter;
  return blockContainer.getAttribute('data-id') || blockOuter.getAttribute('data-id');
}

function isSyncedBlockSourceOuter(element: Element): boolean {
  return !!element.querySelector(':scope > .bn-block > .react-renderer.node-syncedBlockSource');
}

function isSyncedBlockMirrorOuter(element: Element): boolean {
  return !!element.querySelector(':scope > .bn-block > .react-renderer.node-syncedBlockMirror');
}

function isSyncedBlockOuter(element: Element): boolean {
  return isSyncedBlockSourceOuter(element) || isSyncedBlockMirrorOuter(element);
}

function findSyncedBlockOuter(element: Element | null): Element | null {
  let current: Element | null = element;
  while (current) {
    if (current.classList?.contains('bn-block-outer') && isSyncedBlockOuter(current)) {
      return current;
    }
    current = current.parentElement;
  }
  return null;
}

function getInactiveSyncedBlockOuter(blockOuter: Element | null): Element | null {
  if (!blockOuter) return null;
  const syncOuter = findSyncedBlockOuter(blockOuter);
  if (!syncOuter) return null;
  if (syncOuter.querySelector('.react-renderer.node-syncedBlockSource[data-sync-source-active="true"], .react-renderer.node-syncedBlockMirror[data-sync-source-active="true"]')) return null;
  const active = document.activeElement;
  if (active && syncOuter.contains(active)) return null;
  return syncOuter;
}

function resolveSideMenuTarget(button: HTMLElement): { blockId: string; usesInactiveSyncBlock: boolean } | null {
  const sideMenu = button.closest('.bn-side-menu');
  if (!sideMenu) return null;

  const localOuter = sideMenu.closest('.bn-block-outer');
  const localSyncOuter = getInactiveSyncedBlockOuter(localOuter);
  if (localSyncOuter) {
    const blockId = getBlockIdFromOuter(localSyncOuter);
    return blockId ? { blockId, usesInactiveSyncBlock: true } : null;
  }
  const localId = getBlockIdFromOuter(localOuter);
  if (localId) return { blockId: localId, usesInactiveSyncBlock: false };

  const wrapper = sideMenu.closest('[data-floating-ui-focusable]');
  if (!wrapper) return null;
  const wrapperRect = wrapper.getBoundingClientRect();
  const elements = document.elementsFromPoint(wrapperRect.right + 20, wrapperRect.top + 2);
  for (const el of elements) {
    const blockOuter = (el as HTMLElement).closest('.bn-block-outer');
    if (!blockOuter) continue;
    const syncOuter = getInactiveSyncedBlockOuter(blockOuter);
    const blockId = getBlockIdFromOuter(syncOuter || blockOuter);
    return blockId ? { blockId, usesInactiveSyncBlock: !!syncOuter } : null;
  }
  return null;
}

function resolveSideMenuTargetBlockId(button: HTMLElement): string | null {
  return resolveSideMenuTarget(button)?.blockId || null;
}

let lastAddButtonInsert: { blockId: string; at: number } | null = null;

const SideMenuButton: React.FC<{
  className?: string;
  onClick?: (e: React.MouseEvent) => void;
  icon?: ReactNode;
  draggable?: boolean;
  onDragStart?: (e: React.DragEvent) => void;
  onDragEnd?: (e: React.DragEvent) => void;
  label?: string;
  children?: ReactNode;
}> = (props) => {
  const { className, onClick, icon, draggable, onDragStart, onDragEnd, label, children } = props;
  const buttonRef = useRef<HTMLButtonElement>(null);
  const editor = useBlockNoteEditor();

  // Multi-block drag state
  const multiDragRef = useRef<{
    primaryId: string;
    otherIds: string[];
    beforeBlocks: Array<{ id: string; data: any }>;
    afterBlocks: Array<{ id: string; data: any }>;
  } | null>(null);
  const multiDragGhostRef = useRef<{ ghost: HTMLDivElement; moveGhost: (de: DragEvent) => void } | null>(null);

  // Intercept "+" button click: insert one empty block without opening slash menu.
  const handleClick = useCallback((e: React.MouseEvent) => {
    // Detect if this is the "+" add button (not the drag handle)
    const isAddButton = !draggable;
    if (isAddButton && editor) {
      const target = buttonRef.current ? resolveSideMenuTarget(buttonRef.current) : null;
      if (!target) return;
      e.preventDefault();
      e.stopPropagation();
      e.nativeEvent.stopImmediatePropagation();

      const blockId = target.blockId;
      const now = performance.now();
      if (lastAddButtonInsert?.blockId === blockId && now - lastAddButtonInsert.at < 250) return;
      lastAddButtonInsert = { blockId, at: now };

      const block = editor.getBlock?.(blockId);
      const isToggleBlock = block?.type === 'toggleListItem' || (block?.type === 'heading' && block?.props?.isToggleable);
      const hasChildren = Array.isArray(block?.children) && block.children.length > 0;
      const blockOuter = buttonRef.current?.closest('.bn-block-outer') ||
        document.querySelector(`.bn-block-outer:has(> [data-id="${blockId}"])`);
      const toggleWrapper = blockOuter?.querySelector('.bn-toggle-wrapper');
      const isExpandedEmptyToggle = isToggleBlock && !hasChildren && toggleWrapper?.getAttribute('data-show-children') === 'true';

      if (isExpandedEmptyToggle) {
        const updatedBlock = editor.updateBlock(blockId, { children: [{}] } as any);
        editor.focus();
        editor.setTextCursorPosition(updatedBlock.children[0].id, 'end');
        return;
      }

      // Insert a new empty paragraph block after the current block
      const newBlocks = editor.insertBlocks([{ type: 'paragraph' }], blockId, 'after');
      if (newBlocks.length > 0) {
        // Focus the new block
        editor.focus();
        editor.setTextCursorPosition(newBlocks[0], 'end');
      }
      return;
    }

    // For drag handle, use original behavior
    onClick?.(e);
  }, [draggable, editor, onClick]);

  // 使用原生 DOM 事件，确保 dispatchEvent 和真实点击都能触发
  useEffect(() => {
    const btn = buttonRef.current;
    if (!btn || !draggable) return;

    const handleNativeClick = () => {
      const sideMenu = btn.closest('.bn-side-menu');
      if (!sideMenu) return;

      const targetBlockId = syntheticDragHandleTarget?.blockId || resolveSideMenuTargetBlockId(btn);
      if (!targetBlockId) return;

      // Don't override multi-selection if block is already selected
      const currentSelection = getSelectedBlockIds();
      if (currentSelection.includes(targetBlockId) && currentSelection.length > 1) return;

      // 延迟到 BlockNote/ProseMirror 重渲染完成后再应用样式
      setTimeout(() => {
        setBlockSelection([targetBlockId]);
        const targetBlock = findBlockDeep(editor.document, targetBlockId);
        if (targetBlock?.type === 'database') {
          document.dispatchEvent(new CustomEvent('akdb-editor-drag-select', {
            detail: { blockId: targetBlockId, mode: 'block' },
          }));
        }
      }, 100);
    };

    // Native dragstart: capture multi-block data & share for sidebar drops
    const handleNativeDragStart = (e: Event) => {
      multiDragRef.current = null;

      // Find block ID the same way as handleNativeClick (side menu is in a floating portal)
      const blockId = resolveSideMenuTargetBlockId(btn);
      if (!blockId) return;

      // ★ Always save block data for sidebar drop detection (single & multi block)
      const currentBlock = findBlockDeep(editor.document, blockId);
      const selectedIds = getSelectedBlockIds();
      const isMultiBlock = selectedIds.includes(blockId) && selectedIds.length > 1;

      if (currentBlock) {
        if (isMultiBlock) {
          // Multi-block: save ALL selected blocks
          const allBlocks: Array<{ id: string; type: string; props: any; content: any; children: any }> = [];
          for (const id of selectedIds) {
            const b = findBlockDeep(editor.document, id);
            if (b) allBlocks.push({ id, type: b.type, props: { ...(b.props as any) }, content: b.content, children: b.children });
          }
          setBlockDragData({
            blocks: allBlocks.map(({ type, props, content, children }) => ({ type, props, content, children })),
            blockIds: allBlocks.map(b => b.id),
          });
        } else {
          // Single block
          setBlockDragData({
            blocks: [{
              type: currentBlock.type,
              props: { ...(currentBlock.props as any) },
              content: currentBlock.content,
              children: currentBlock.children,
            }],
            blockIds: [blockId],
          });
        }

        const dragEvt = e as DragEvent;
        if (dragEvt.dataTransfer) {
          dragEvt.dataTransfer.effectAllowed = 'move';
          dragEvt.dataTransfer.setData('application/x-blocknote-block', blockId);
        }
      }

      if (!isMultiBlock) return;

      const allBlocks = editor.document;
      const primaryIndex = allBlocks.findIndex(b => b.id === blockId);

      const beforeBlocks: Array<{ index: number; id: string; data: any }> = [];
      const afterBlocks: Array<{ index: number; id: string; data: any }> = [];

      for (const id of selectedIds) {
        if (id === blockId) continue;
        const idx = allBlocks.findIndex(b => b.id === id);
        const block = allBlocks[idx];
        if (!block) continue;
        const blockData = { type: block.type, props: { ...block.props }, content: block.content, children: block.children };
        if (idx < primaryIndex) {
          beforeBlocks.push({ index: idx, id, data: blockData });
        } else {
          afterBlocks.push({ index: idx, id, data: blockData });
        }
      }

      beforeBlocks.sort((a, b) => a.index - b.index);
      afterBlocks.sort((a, b) => a.index - b.index);

      multiDragRef.current = {
        primaryId: blockId,
        otherIds: [...beforeBlocks, ...afterBlocks].map(b => b.id),
        beforeBlocks,
        afterBlocks,
      };

      // Visual feedback: mark selected blocks as being dragged
      for (const id of selectedIds) {
        const blockEl = document.querySelector(`[data-id="${id}"]`);
        const outer = blockEl?.closest('.bn-block-outer') as HTMLElement | null;
        if (outer) outer.dataset.multiDrag = '';
      }

      // --- Custom floating ghost (replaces native drag image) ---
      // Get editor width for ghost sizing
      const editorEl = document.querySelector('.bn-editor');
      const editorWidth = editorEl ? editorEl.getBoundingClientRect().width : 600;

      const ghost = document.createElement('div');
      ghost.style.cssText = `position:fixed;z-index:99999;pointer-events:none;opacity:0.7;width:${editorWidth}px;`;

      // Wrap with inline styles matching editor appearance (no bn-* classes to avoid BlockNote interference)
      const ghostRoot = document.createElement('div');
      const ghostEditor = document.createElement('div');
      ghostEditor.style.cssText = 'font-size:16px;line-height:1.5;color:#2c2c2b;padding:0;';
      ghostRoot.appendChild(ghostEditor);

      for (const id of selectedIds) {
        const blockEl = document.querySelector(`[data-id="${id}"]`);
        const outer = blockEl?.closest('.bn-block-outer') as HTMLElement | null;
        if (outer) {
          const clone = outer.cloneNode(true) as HTMLElement;
          clone.removeAttribute('data-multi-drag');
          // Strip BlockNote-specific attributes so its internal drag system ignores the ghost
          clone.querySelectorAll('[data-id]').forEach(el => el.removeAttribute('data-id'));
          clone.querySelectorAll('[data-node-type]').forEach(el => el.removeAttribute('data-node-type'));
          clone.querySelectorAll('[data-content-type]').forEach(el => {
            // Keep the attribute for styling but prefix to avoid BlockNote recognition
            const val = el.getAttribute('data-content-type');
            if (val) {
              el.removeAttribute('data-content-type');
              el.setAttribute('data-ghost-content-type', val);
            }
          });
          ghostEditor.appendChild(clone);
        }
      }

      ghost.appendChild(ghostRoot);
      document.body.appendChild(ghost);

      // Position ghost at mouse
      const dragEvt = e as DragEvent;
      ghost.style.left = `${dragEvt.clientX + 4}px`;
      ghost.style.top = `${dragEvt.clientY + 4}px`;

      // Move ghost with drag events
      const moveGhost = (de: DragEvent) => {
        // Last drag event has clientX/clientY = 0, skip it
        if (de.clientX === 0 && de.clientY === 0) return;
        ghost.style.left = `${de.clientX + 4}px`;
        ghost.style.top = `${de.clientY + 4}px`;
      };
      btn.addEventListener('drag', moveGhost);
      multiDragGhostRef.current = { ghost, moveGhost };

      // Hide BlockNote's native drag ghost: add body class so CSS makes .bn-drag-preview
      // invisible BEFORE BlockNote creates it and calls setDragImage.
      document.body.classList.add('multi-drag-active');
    };

    // Native dragend: move other blocks to join the primary, or handle sidebar drop
    const handleNativeDragEnd = () => {
      // Remove body class that hides native drag preview
      document.body.classList.remove('multi-drag-active');
      // Also clean up sidebar drag class (in case drag ends outside sidebar)
      document.body.classList.remove('sidebar-block-drag-active');

      // Clean up floating ghost
      if (multiDragGhostRef.current) {
        const { ghost, moveGhost } = multiDragGhostRef.current;
        btn.removeEventListener('drag', moveGhost);
        ghost.remove();
        multiDragGhostRef.current = null;
      }

      // ★ Check if sidebar handled the drop → remove blocks from editor
      if (isDragHandled()) {
        const handledData = getBlockDragData();
        clearBlockDragData();
        if (multiDragRef.current) {
          const { primaryId, otherIds } = multiDragRef.current;
          try { editor.removeBlocks([primaryId, ...otherIds] as any); } catch {}
          multiDragRef.current = null;
        } else if (handledData?.blockIds?.length) {
          try { editor.removeBlocks(handledData.blockIds as any); } catch {}
        }
        // Clean up multi-drag visual feedback
        document.querySelectorAll('[data-multi-drag]').forEach(el => {
          delete (el as HTMLElement).dataset.multiDrag;
        });
        setBlockSelection(null);
        return;
      }

      // ★ Always clear block drag data — prevents stale state from confusing
      // BlockDropOverlay on subsequent drags (single-block editor-internal drags
      // skip the multiDragRef path and would not reach this cleanup otherwise).
      clearBlockDragData();

      if (!multiDragRef.current) {
        // Single block drag: BlockNote handled the repositioning, sync subpage order
        syncSubpageOrderToBackend(editor);
        return;
      }

      const captured = multiDragRef.current;
      multiDragRef.current = null;

      const { primaryId, otherIds, beforeBlocks, afterBlocks } = captured;
      const currentDoc = editor.document;

      // Remove other selected blocks (skip if already gone)
      const existingOtherIds = otherIds.filter(id => currentDoc.some(b => b.id === id));
      if (existingOtherIds.length > 0) {
        editor.removeBlocks(existingOtherIds as any);
      }

      // Re-fetch primary after removal (position may have changed)
      const docAfterRemove = editor.document;
      if (!docAfterRemove.some(b => b.id === primaryId)) {
        setBlockSelection(null);
        return;
      }

      // Insert "after" blocks after the primary (in order)
      if (afterBlocks.length > 0) {
        editor.insertBlocks(afterBlocks.map(b => b.data) as any, primaryId as any, 'after');
      }

      // Insert "before" blocks before the primary (in order)
      if (beforeBlocks.length > 0) {
        editor.insertBlocks(beforeBlocks.map(b => b.data) as any, primaryId as any, 'before');
      }

      setBlockSelection(null);

      // Sync subpage block order to backend if subpage blocks were reordered
      syncSubpageOrderToBackend(editor);

      // Clean up multi-drag visual feedback
      document.querySelectorAll('[data-multi-drag]').forEach(el => {
        delete (el as HTMLElement).dataset.multiDrag;
      });
    };

    btn.addEventListener('click', handleNativeClick);
    btn.addEventListener('dragstart', handleNativeDragStart);
    btn.addEventListener('dragend', handleNativeDragEnd);
    return () => {
      btn.removeEventListener('click', handleNativeClick);
      btn.removeEventListener('dragstart', handleNativeDragStart);
      btn.removeEventListener('dragend', handleNativeDragEnd);
    };
  }, [draggable, editor]);

  return (
    <button
      ref={buttonRef}
      className={className}
      onClick={draggable ? handleClick : undefined}
      onClickCapture={!draggable ? handleClick : undefined}
      draggable={draggable}
      onDragStart={onDragStart}
      onDragEnd={onDragEnd}
      aria-label={label}
      type="button"
    >
      {children || icon}
    </button>
  );
};

// ==================== Generic Menu ====================
const GenericMenuRoot: React.FC<{
  sub?: boolean;
  onOpenChange?: (open: boolean) => void;
  position?: string;
  children?: ReactNode;
}> = (props) => {
  const { onOpenChange, position, children } = props;
  const [isOpen, setIsOpen] = useState(false);
  const ownsOpenStateRef = useRef(false);

  const setOpen = useCallback((open: boolean) => {
    setIsOpen(open);
    ownsOpenStateRef.current = open;
    dragMenuOpen = open;
    // Keep side menu visible and active while drag menu is open
    // Use body class so CSS selector `body.drag-menu-open` has enough specificity
    if (open) {
      document.body.classList.add('drag-menu-open');
    } else {
      document.body.classList.remove('drag-menu-open');
      syntheticDragHandleTarget = null;
    }
    onOpenChange?.(open);
  }, [onOpenChange]);

  useEffect(() => {
    return () => {
      if (!ownsOpenStateRef.current) return;
      dragMenuOpen = false;
      syntheticDragHandleTarget = null;
      document.body.classList.remove('drag-menu-open');
    };
  }, []);

  return (
    <MenuContext.Provider value={{ isOpen, setOpen, position }}>
      <div style={{ position: 'relative', display: 'inline-flex', alignItems: 'center' }}>
        {children}
      </div>
    </MenuContext.Provider>
  );
};

const GenericMenuTrigger: React.FC<{ children?: ReactNode; sub?: boolean }> = (props) => {
  const { children } = props;
  const { isOpen, setOpen } = useContext(MenuContext);

  // Inject click handler into child element to toggle menu
  if (React.isValidElement(children)) {
    return React.cloneElement(children as React.ReactElement<any>, {
      onClick: (e: React.MouseEvent) => {
        // Call original onClick if it exists
        const originalOnClick = (children as any).props?.onClick;
        if (originalOnClick) originalOnClick(e);
        setOpen(!isOpen);
      },
    });
  }

  return <>{children}</>;
};

const GenericMenuDropdown: React.FC<{ className?: string; children?: ReactNode; sub?: boolean }> = forwardRef((props, ref) => {
  const { className, children, sub } = props;
  const { isOpen, setOpen, position } = useContext(MenuContext);
  const dropdownRef = useRef<HTMLDivElement>(null);

  // Calculate fixed position for drag handle menu during render (before DOM commit).
  // Portal to document.body so position:fixed is truly viewport-relative,
  // unaffected by the floating-ui ancestor's CSS transform.
  // Horizontal position and the initial top come from the drag handle rect here;
  // the final top is corrected after mount by measuring the real menu height
  // (useLayoutEffect below). We measure instead of estimating from CSS because
  // font metrics / line-height rounding make item-height estimates drift.
  const dragHandleStyle = useMemo(() => {
    if (!isOpen || sub) return null;

    let handleRect = syntheticDragHandleTarget?.rect || null;
    if (!handleRect) {
      // Find the currently visible drag handle button
      const allHandles = document.querySelectorAll('[aria-label="打开菜单"]');
      let dragHandle: HTMLElement | null = null;
      for (const h of allHandles) {
        if ((h as HTMLElement).closest('[data-sync-source-menu="true"]')) continue;
        const r = h.getBoundingClientRect();
        if (r.width > 0 && r.height > 0) {
          dragHandle = h as HTMLElement;
          break;
        }
      }
      if (!dragHandle) return null;
      handleRect = dragHandle.getBoundingClientRect();
    }
    const menuWidth = 220; // drag handle menu width (matches CSS min-width)
    const gap = 4;

    // Left space from viewport left edge to drag handle left edge (includes sidebar)
    const leftSpace = handleRect.left;

    let left: number;
    if (leftSpace >= menuWidth + gap) {
      // Enough space on the left — pop left
      left = handleRect.left - menuWidth - gap;
    } else {
      // Not enough space on the left — pop right, start after the drag handle
      left = handleRect.right + gap;
      // Clamp if overflows right edge
      if (left + menuWidth > window.innerWidth - gap) {
        left = window.innerWidth - menuWidth - gap;
      }
    }

    return {
      position: 'fixed' as const,
      left: `${left}px`,
      top: `${handleRect.top}px`, // initial; clamped to viewport after measuring real height
      width: `${menuWidth}px`,
      zIndex: 10000,
    };
  }, [isOpen, sub]);

  // After the drag-handle menu mounts, measure its real height and clamp the
  // top so the bottom never overflows the viewport. Runs synchronously before
  // paint, so there is no flicker. `dragHandleStyle` is memoised on [isOpen, sub],
  // so React keeps the same inline-style object across re-renders and won't
  // overwrite the top we patch in here.
  useLayoutEffect(() => {
    if (!isOpen || sub) return;
    const el = dropdownRef.current;
    if (!el) return;
    const height = el.getBoundingClientRect().height;
    if (height === 0) return;
    const gap = 4;
    const bottomLimit = window.innerHeight - height - gap;
    const currentTop = parseFloat(el.style.top) || 0;
    const nextTop = Math.max(gap, Math.min(currentTop, bottomLimit));
    if (Math.abs(nextTop - currentTop) >= 0.5) {
      el.style.top = `${nextTop}px`;
    }
  }, [isOpen, sub, dragHandleStyle]);

  useEffect(() => {
    if (!isOpen) return;

    const handleClickOutside = (e: MouseEvent) => {
      const target = e.target as Node;
      if (dropdownRef.current?.contains(target)) return;
      const sideMenu = document.querySelector('.bn-side-menu');
      if (sideMenu?.contains(target)) return;
      setOpen(false);
    };

    const timer = setTimeout(() => {
      document.addEventListener('mousedown', handleClickOutside);
    }, 0);
    return () => {
      clearTimeout(timer);
      document.removeEventListener('mousedown', handleClickOutside);
    };
  }, [isOpen, setOpen]);

  useEffect(() => {
    if (!isOpen) return;
    const handleKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        setOpen(false);
      }
    };
    document.addEventListener('keydown', handleKeyDown);
    return () => document.removeEventListener('keydown', handleKeyDown);
  }, [isOpen, setOpen]);

  if (!isOpen) return null;

  const setRefs = (node: HTMLDivElement | null) => {
    (dropdownRef as any).current = node;
    if (typeof ref === 'function') ref(node);
    else if (ref) (ref as any).current = node;
  };

  // Drag handle menu — portal to body, fixed positioning (avoids transform ancestor)
  if (dragHandleStyle) {
    return createPortal(
      <div ref={setRefs} className={className} style={dragHandleStyle}>
        <DragHandleMenuContent onClose={() => setOpen(false)} />
      </div>,
      document.body
    );
  }

  // Other menus / sub-menus — absolute positioning within parent
  return (
    <div
      ref={setRefs}
      className={className}
      style={{
        position: 'absolute',
        zIndex: 10000,
        ...(position?.includes('left') ? { right: '100%', marginRight: 4 } : { left: '100%', marginLeft: 4 }),
        top: 0,
      }}
    >
      {children}
    </div>
  );
});

const GenericMenuItem: React.FC<{
  className?: string;
  children?: ReactNode;
  icon?: ReactNode;
  checked?: boolean;
  onClick?: () => void;
  subTrigger?: boolean;
}> = forwardRef((props, ref) => {
  const { className, children, icon, checked, onClick } = props;
  const { setOpen } = useContext(MenuContext);
  const containerRef = useRef<HTMLDivElement>(null);

  // Check if this item is inside the color picker dropdown — don't close it on selection
  const isInsideColorPicker = () => !!containerRef.current?.closest('.bn-color-picker-dropdown');

  return (
    <div
      ref={(node) => {
        (containerRef as React.MutableRefObject<HTMLDivElement | null>).current = node;
        (ref as React.RefCallback<HTMLDivElement>)?.(node);
      }}
      className={className}
      onClick={() => {
        onClick?.();
        if (!isInsideColorPicker()) {
          setOpen(false);
        }
      }}
      role="menuitem"
    >
      {icon && <span className="bn-menu-item-icon">{icon}</span>}
      {children}
      {checked !== undefined && (
        <span className="bn-menu-item-check">
          {checked ? '✓' : ''}
        </span>
      )}
    </div>
  );
});

const GenericMenuLabel: React.FC<{ className?: string; children?: ReactNode }> = (props) => {
  const { className, children } = props;
  return <div className={className}>{children}</div>;
};

const GenericMenuDivider: React.FC<{ className?: string }> = (props) => {
  const { className } = props;
  return <hr className={className} />;
};

const GenericMenuButton: React.FC<{
  className?: string;
  onClick?: (e: React.MouseEvent) => void;
  icon?: ReactNode;
  draggable?: boolean;
  onDragStart?: (e: React.DragEvent) => void;
  onDragEnd?: (e: React.DragEvent) => void;
  label?: string;
  children?: ReactNode;
}> = (props) => {
  const { className, onClick, icon, draggable, onDragStart, onDragEnd, label, children } = props;
  return (
    <button
      className={className}
      onClick={onClick}
      draggable={draggable}
      onDragStart={onDragStart}
      onDragEnd={onDragEnd}
      aria-label={label}
      type="button"
    >
      {children || icon}
    </button>
  );
};

// ==================== Generic Popover ====================
const GenericPopoverRoot: React.FC<{
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
  position?: string;
  portalRoot?: HTMLElement | null;
  children?: ReactNode;
}> = (props) => {
  const { open, onOpenChange, children } = props;
  const [internalOpen, setInternalOpen] = useState(false);
  const isOpen = open ?? internalOpen;
  const setOpen = useCallback((o: boolean) => {
    setInternalOpen(o);
    onOpenChange?.(o);
  }, [onOpenChange]);

  return (
    <PopoverContext.Provider value={{ isOpen, setOpen }}>
      {children}
    </PopoverContext.Provider>
  );
};

const GenericPopoverTrigger: React.FC<{ children?: ReactNode }> = (props) => {
  return <>{props.children}</>;
};

const GenericPopoverContent: React.FC<{
  className?: string;
  variant?: string;
  children?: ReactNode;
}> = (props) => {
  const { className, children } = props;
  const { isOpen } = useContext(PopoverContext);

  if (!isOpen) return null;

  return (
    <div className={className}>
      {children}
    </div>
  );
};

// ==================== Toolbar (FormattingToolbar & LinkToolbar) ====================
const ToolbarRoot: React.FC<{
  className?: string;
  children?: ReactNode;
  onMouseEnter?: () => void;
  onMouseLeave?: () => void;
  variant?: string;
}> = (props) => {
  const { className, children, onMouseEnter, onMouseLeave } = props;
  return (
    <div className={className} onMouseEnter={onMouseEnter} onMouseLeave={onMouseLeave}>
      {children}
    </div>
  );
};

const ToolbarButton: React.FC<{
  className?: string;
  mainTooltip?: string;
  secondaryTooltip?: string;
  icon?: ReactNode;
  onClick?: (e: React.MouseEvent) => void;
  isSelected?: boolean;
  isDisabled?: boolean;
  variant?: string;
  label?: string;
  children?: ReactNode;
}> = (props) => {
  const { className, icon, onClick, isSelected, isDisabled, label, children } = props;
  return (
    <button
      className={className}
      onClick={onClick}
      disabled={isDisabled}
      aria-label={label}
      data-selected={isSelected || undefined}
      type="button"
    >
      {children || icon}
    </button>
  );
};

const ToolbarSelect: React.FC<{
  className?: string;
  items: Array<{
    text: string;
    icon: ReactNode;
    onClick: () => void;
    isSelected: boolean;
    isDisabled?: boolean;
  }>;
  isDisabled?: boolean;
}> = (props) => {
  const { className, items, isDisabled } = props;
  const [isOpen, setIsOpen] = useState(false);
  const selectedItem = items.find((item) => item.isSelected);
  const dropdownRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!isOpen) return;
    const handleClickOutside = (e: MouseEvent) => {
      if (dropdownRef.current && !dropdownRef.current.contains(e.target as Node)) {
        setIsOpen(false);
      }
    };
    const timer = setTimeout(() => {
      document.addEventListener('mousedown', handleClickOutside);
    }, 0);
    return () => {
      clearTimeout(timer);
      document.removeEventListener('mousedown', handleClickOutside);
    };
  }, [isOpen]);

  return (
    <div ref={dropdownRef} className={className} style={{ position: 'relative' }}>
      <button
        onClick={() => setIsOpen(!isOpen)}
        disabled={isDisabled}
        type="button"
      >
        {selectedItem?.icon}
      </button>
      {isOpen && (
        <div className="bn-select-dropdown">
          {items.map((item, i) => (
            <div key={i} onClick={() => { item.onClick(); setIsOpen(false); }}>
              {item.icon}
              {item.text}
            </div>
          ))}
        </div>
      )}
    </div>
  );
};

// ==================== Suggestion Menu ====================

// Desired group order — must match PageEditor's customZh group names
export const GROUP_ORDER = ['基础区块', '高级区块', '列表', '媒体', '行内元素', '其他'];

const SuggestionMenuRoot: React.FC<{
  id?: string;
  className?: string;
  children?: ReactNode;
}> = (props) => {
  const { id, className, children } = props;
  const menuRef = useRef<HTMLDivElement>(null);
  const keyboardIdxRef = useRef(-1);
  const hoveredIdxRef = useRef(-1);
  const [keyboardActive, setKeyboardActive] = useState(false);
  const [keyboardIdx, setKeyboardIdx] = useState(-1);

  // Intercept keyboard navigation — bypass BlockNote's internal handler
  useEffect(() => {
    const handleKeyDown = (e: KeyboardEvent) => {
      const menu = menuRef.current;
      if (!menu || !menu.offsetParent) return;

      const items = menu.querySelectorAll('.bn-suggestion-menu-item');
      const len = items.length;
      if (len === 0) return;

      if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
        e.preventDefault();
        e.stopPropagation();

        // If already in keyboard mode, continue from keyboard position;
        // otherwise (first press) start from hovered position if mouse is over an item
        let current = -1;
        if (keyboardIdxRef.current >= 0) {
          current = keyboardIdxRef.current;
        } else if (hoveredIdxRef.current >= 0) {
          current = hoveredIdxRef.current;
        }

        let newIdx: number;
        if (current < 0) {
          newIdx = e.key === 'ArrowDown' ? 0 : len - 1;
        } else {
          newIdx = e.key === 'ArrowDown'
            ? (current + 1) % len
            : (current - 1 + len) % len;
        }

        keyboardIdxRef.current = newIdx;
        setKeyboardIdx(newIdx);
        setKeyboardActive(true);
      }

      if (e.key === 'Enter') {
        const idx = keyboardIdxRef.current >= 0 ? keyboardIdxRef.current : hoveredIdxRef.current;
        if (idx >= 0 && idx < len) {
          e.preventDefault();
          e.stopPropagation();
          (items[idx] as HTMLElement).click();
        }
      }
    };

    document.addEventListener('keydown', handleKeyDown, true);
    return () => document.removeEventListener('keydown', handleKeyDown, true);
  }, []);

  // Track mouse hover via event delegation
  const handleMouseMove = useCallback((e: React.MouseEvent) => {
    const menu = menuRef.current;
    if (!menu) return;
    const target = (e.target as HTMLElement).closest('.bn-suggestion-menu-item') as HTMLElement | null;
    if (!target) return;
    const items = menu.querySelectorAll('.bn-suggestion-menu-item');
    const idx = Array.from(items).indexOf(target);
    if (idx >= 0) {
      hoveredIdxRef.current = idx;
      // Mouse takes over from keyboard
      setKeyboardActive(false);
      setKeyboardIdx(-1);
      keyboardIdxRef.current = -1;
    }
  }, []);

  const handleMouseLeave = useCallback(() => {
    hoveredIdxRef.current = -1;
    // Reset everything — next arrow key starts from beginning
    setKeyboardActive(false);
    setKeyboardIdx(-1);
    keyboardIdxRef.current = -1;
  }, []);

  // Apply data-selected via DOM — overrides BlockNote's React-managed attribute
  useLayoutEffect(() => {
    const menu = menuRef.current;
    if (!menu) return;
    const items = menu.querySelectorAll('.bn-suggestion-menu-item');
    items.forEach((item, i) => {
      if (keyboardActive && i === keyboardIdx) {
        item.setAttribute('data-selected', 'true');
      } else {
        item.removeAttribute('data-selected');
      }
    });
    // 键盘导航时，让选中项滚到菜单可视区域
    // 只改 menu.scrollTop 而不用 scrollIntoView —— scrollIntoView 会滚动所有
    // 可滚动祖先（页面/编辑器都会跟着跳），改 scrollTop 只滚菜单本身
    if (keyboardActive && keyboardIdx >= 0 && keyboardIdx < items.length) {
      const item = items[keyboardIdx] as HTMLElement;
      const menuRect = menu.getBoundingClientRect();
      const itemRect = item.getBoundingClientRect();
      if (itemRect.top < menuRect.top) {
        menu.scrollTop -= menuRect.top - itemRect.top;
      } else if (itemRect.bottom > menuRect.bottom) {
        menu.scrollTop += itemRect.bottom - menuRect.bottom;
      }
    }
  }, [keyboardActive, keyboardIdx]);

  // Reset state ONLY when items count actually changes (real query filtering),
  // NOT on every BlockNote re-render (which always creates a new children reference).
  // BlockNote passes a new children prop on every keystroke/re-render even when
  // the visible items are identical, so comparing by reference would reset
  // keyboardIdxRef to -1 on every key press and break navigation.
  const prevItemCountRef = useRef(0);
  useLayoutEffect(() => {
    const menu = menuRef.current;
    if (!menu) return;
    const currentItemCount = menu.querySelectorAll('.bn-suggestion-menu-item').length;
    if (prevItemCountRef.current !== 0 && currentItemCount !== prevItemCountRef.current) {
      hoveredIdxRef.current = -1;
      keyboardIdxRef.current = -1;
      setKeyboardActive(false);
      setKeyboardIdx(-1);
    }
    prevItemCountRef.current = currentItemCount;
  }, [children]);

  return (
    <div
      ref={menuRef}
      id={id}
      className={className}
      onMouseLeave={handleMouseLeave}
      onMouseMove={handleMouseMove}
      data-keyboard-active={keyboardActive || undefined}
    >
      {children}
    </div>
  );
};

// Markdown shortcuts shown on the right side of each slash menu item
const SLASH_MENU_SHORTCUTS: Record<string, string> = {
  heading: '#',
  heading_2: '##',
  heading_3: '###',
  heading_4: '####',
  heading_5: '#####',
  heading_6: '######',
  toggle_heading: '#>',
  toggle_heading_2: '##>',
  toggle_heading_3: '###>',
  toggle_heading_4: '####>',
  paragraph: '',
  bullet_list: '-',
  numbered_list: '1.',
  check_list: '[]',
  toggle_list: '',
  quote: '>',
  code_block: '```',
  divider: '---',
  table: '||',
  mark: '',
  image: '',
  video: '',
  audio: '',
  file: '',
  emoji: '',
  page_break: '---',
};

// English names shown as light gray text after Chinese title
export const SLASH_MENU_ENGLISH: Record<string, string> = {
  heading: 'Heading 1',
  heading_2: 'Heading 2',
  heading_3: 'Heading 3',
  heading_4: 'Heading 4',
  heading_5: 'Heading 5',
  heading_6: 'Heading 6',
  toggle_heading: 'Toggle Heading 1',
  toggle_heading_2: 'Toggle Heading 2',
  toggle_heading_3: 'Toggle Heading 3',
  toggle_heading_4: 'Toggle Heading 4',
  paragraph: 'Text',
  bullet_list: 'Bullet List',
  numbered_list: 'Numbered List',
  check_list: 'To-do List',
  toggle_list: 'Toggle',
  quote: 'Quote',
  mark: 'Mark',
  code_block: 'Code',
  divider: 'Divider',
  table: 'Table',
  image: 'Image',
  video: 'Video',
  audio: 'Audio',
  file: 'File',
  emoji: 'Emoji',
  page_break: 'Page Break',
  subpage: 'Subpage',
  columns: 'Columns',
  inline_checkbox: 'Inline Checkbox',
};

const SuggestionMenuItem: React.FC<{
  className?: string;
  id?: string;
  isSelected: boolean;
  onClick: () => void;
  item: any;
}> = (props) => {
  const { className, id, isSelected, onClick, item } = props;
  const shortcut = SLASH_MENU_SHORTCUTS[item.key] || '';
  const english = SLASH_MENU_ENGLISH[item.key] || '';
  return (
    <div
      id={id}
      className={className}
      onClick={onClick}
      data-selected={isSelected || undefined}
    >
      {item.icon && <span className="bn-suggestion-menu-item-icon">{item.icon}</span>}
      <span className="bn-suggestion-menu-item-title">
        {item.title || item.name}
        {english && <span className="bn-suggestion-menu-item-en">{english}</span>}
      </span>
      {shortcut && <span className="bn-suggestion-menu-item-shortcut">{shortcut}</span>}
    </div>
  );
};

const SuggestionMenuEmptyItem: React.FC<{
  className?: string;
  children?: ReactNode;
}> = (props) => {
  return <div className={props.className}>{props.children || 'No results'}</div>;
};

const SuggestionMenuLabel: React.FC<{
  className?: string;
  children?: ReactNode;
}> = (props) => {
  return <div className={props.className}>{props.children}</div>;
};

const SuggestionMenuLoader: React.FC<{
  className?: string;
}> = (props) => {
  return <div className={props.className}>Loading...</div>;
};

// ==================== Grid Suggestion Menu ====================
const GridSuggestionMenuRoot: React.FC<{
  id?: string;
  columns: number;
  className?: string;
  children?: ReactNode;
}> = (props) => {
  const { id, columns, className, children } = props;
  const editor = useBlockNoteEditor();
  const items = React.Children.toArray(children).filter(React.isValidElement);

  const handleSelectEmoji = (emoji: string) => {
    const matchedItem = items.find((child) => (child.props as any).item?.icon === emoji);
    if (matchedItem) {
      (matchedItem.props as any).onClick?.();
      return;
    }

    editor.insertInlineContent(`${emoji} `);
  };

  return (
    <div
      id={id}
      className={`${className || ''} bn-grid-suggestion-menu-proxy`}
      style={{ display: 'grid', gridTemplateColumns: `repeat(${columns}, 1fr)` }}
    >
      <PageIcon
        icon={null}
        compact
        autoOpen
        emojiOnly
        triggerClassName="bn-grid-suggestion-menu-trigger"
        onSelect={handleSelectEmoji}
      />
      <div hidden>{children}</div>
    </div>
  );
};

const GridSuggestionMenuItem: React.FC<{
  className?: string;
  id?: string;
  isSelected: boolean;
  onClick: () => void;
  item: any;
}> = (props) => {
  const { className, id, isSelected, onClick, item } = props;
  return (
    <div
      id={id}
      className={className}
      onClick={onClick}
      data-selected={isSelected || undefined}
    >
      {item.icon && <span>{item.icon}</span>}
    </div>
  );
};

const GridSuggestionMenuEmptyItem: React.FC<{
  columns: number;
  className?: string;
  children?: ReactNode;
}> = (props) => {
  return <div className={props.className}>{props.children || 'No results'}</div>;
};

const GridSuggestionMenuLoader: React.FC<{
  columns: number;
  className?: string;
  children?: ReactNode;
}> = (props) => {
  return <div className={props.className}>{props.children || 'Loading...'}</div>;
};

// ==================== Generic Form ====================
const FormRoot: React.FC<{ children?: ReactNode }> = (props) => {
  return <div>{props.children}</div>;
};

const FilePanelRoot: React.FC<{
  className?: string;
  tabs: { name: string; tabPanel: ReactNode }[];
  openTab: string;
  setOpenTab: (name: string) => void;
  defaultOpenTab: string;
  loading: boolean;
}> = (props) => {
  const { className, tabs, openTab, setOpenTab, loading } = props;
  const activeTab = tabs.find((tab) => tab.name === openTab) || tabs[0];
  const getTabLabel = (name: string) => name === '嵌入' ? '链接' : name;

  return (
    <div
      className={className}
      onPointerDownCapture={(event) => {
        event.preventDefault();
        event.stopPropagation();
      }}
      onMouseDown={(event) => {
        event.preventDefault();
        event.stopPropagation();
      }}
      onClick={(event) => {
        event.stopPropagation();
      }}
    >
      {tabs.length > 1 && (
        <div className="bn-file-panel-tabs">
          {tabs.map((tab) => (
            <button
              key={tab.name}
              type="button"
              className={`bn-file-panel-tab${tab.name === activeTab?.name ? ' is-active' : ''}`}
              onPointerDown={(event) => {
                event.preventDefault();
                event.stopPropagation();
              }}
              onMouseDown={(event) => {
                event.preventDefault();
                event.stopPropagation();
              }}
              onClick={() => setOpenTab(tab.name)}
            >
              {getTabLabel(tab.name)}
            </button>
          ))}
        </div>
      )}
      <div className="bn-file-panel-body" data-loading={loading || undefined}>
        {activeTab?.tabPanel}
      </div>
    </div>
  );
};

const FilePanelButton: React.FC<{
  className?: string;
  onClick?: () => void;
  label?: string;
  children?: ReactNode;
  [key: string]: any;
}> = (props) => {
  const { className, onClick, label, children, ...rest } = props;

  return (
    <button
      type="button"
      className={className}
      onPointerDown={(event) => {
        event.preventDefault();
        event.stopPropagation();
      }}
      onMouseDown={(event) => {
        event.preventDefault();
        event.stopPropagation();
      }}
      onClick={onClick}
      aria-label={label}
      {...rest}
    >
      {children}
    </button>
  );
};

const FilePanelInput = forwardRef<HTMLInputElement, {
  className?: string;
  accept: string;
  value: File | null;
  placeholder: string;
  onChange: (payload: File | null) => void;
  [key: string]: any;
}>((props, ref) => {
  const { className, accept, placeholder, onChange, value: _value, ...rest } = props;
  const inputRef = useRef<HTMLInputElement | null>(null);
  const [selectedName, setSelectedName] = useState('');

  return (
    <div className="bn-file-input-shell">
      <input
        ref={(node) => {
          inputRef.current = node;
          if (typeof ref === 'function') ref(node);
          else if (ref) (ref as any).current = node;
        }}
        type="file"
        className="bn-file-input-native"
        accept={accept}
        onChange={(event) => {
          const file = event.target.files?.[0] || null;
          setSelectedName(file?.name || '');
          onChange(file);
        }}
        {...rest}
      />
      <div className="bn-file-input-stack">
        <button
          type="button"
          className={className}
          onPointerDown={(event) => {
            event.preventDefault();
            event.stopPropagation();
          }}
          onMouseDown={(event) => {
            event.preventDefault();
            event.stopPropagation();
          }}
          onClick={() => inputRef.current?.click()}
        >
          {placeholder || '上传文件'}
        </button>
        {selectedName && (
          <span className="bn-file-input-name">{selectedName}</span>
        )}
      </div>
    </div>
  );
}) as any;

const FilePanelTabPanel: React.FC<{
  className?: string;
  children?: ReactNode;
}> = (props) => {
  const { className, children } = props;
  return (
    <div
      className={className}
      onPointerDownCapture={(event) => {
        event.preventDefault();
        event.stopPropagation();
      }}
      onMouseDown={(event) => {
        event.preventDefault();
        event.stopPropagation();
      }}
      onClick={(event) => {
        event.stopPropagation();
      }}
    >
      {children}
    </div>
  );
};

const FormTextInput = forwardRef<HTMLInputElement, {
  className?: string;
  name?: string;
  label?: string;
  variant?: string;
  icon?: ReactNode;
  rightSection?: ReactNode;
  autoFocus?: boolean;
  placeholder?: string;
  disabled?: boolean;
  value: string;
  onKeyDown: (event: React.KeyboardEvent<HTMLInputElement>) => void;
  onChange: (event: React.ChangeEvent<HTMLInputElement>) => void;
  onSubmit?: () => void;
  autoComplete?: string;
  ['aria-activedescendant']?: string;
  [key: string]: any;
}>((props, ref) => {
  const {
    className,
    name,
    placeholder,
    autoFocus,
    disabled,
    value,
    onKeyDown,
    onChange,
    onSubmit,
    autoComplete,
    ...rest
  } = props;
  return (
    <input
      ref={ref as React.Ref<HTMLInputElement>}
      className={className}
      name={name}
      placeholder={placeholder}
      autoFocus={autoFocus}
      disabled={disabled}
      value={value}
      onPointerDownCapture={(e) => {
        e.preventDefault();
        e.stopPropagation();
      }}
      onMouseDown={(e) => {
        e.preventDefault();
        e.stopPropagation();
      }}
      onClick={(e) => {
        e.stopPropagation();
        const input = e.currentTarget;
        input.focus();
        const end = input.value.length;
        try {
          input.setSelectionRange(end, end);
        } catch {}
      }}
      onKeyDown={(e) => {
        e.stopPropagation();
        onKeyDown(e);
        if (e.key === 'Enter') onSubmit?.();
      }}
      onChange={(e) => {
        e.stopPropagation();
        onChange(e);
      }}
      autoComplete={autoComplete}
      aria-activedescendant={props['aria-activedescendant']}
      {...rest}
    />
  );
});

// ==================== Table Handle ====================
const TableHandleRoot: React.FC<{
  className?: string;
  draggable: boolean;
  onDragStart: (e: React.DragEvent) => void;
  onDragEnd: () => void;
  onClick?: (e: React.MouseEvent) => void;
  style?: React.CSSProperties;
  label?: string;
  children?: ReactNode;
}> = (props) => {
  const { className, draggable, onDragStart, onDragEnd, onClick, style, children } = props;
  return (
    <div
      className={className}
      draggable={draggable}
      onDragStart={onDragStart}
      onDragEnd={onDragEnd}
      onClick={onClick}
      style={style}
    >
      {children}
    </div>
  );
};

const TableHandleExtendButton: React.FC<{
  className?: string;
  onClick: (e: React.MouseEvent) => void;
  onMouseDown: (e: React.MouseEvent) => void;
  children: ReactNode;
}> = (props) => {
  const { className, onClick, onMouseDown, children } = props;
  const tableBlockId = useExtensionState(TableHandlesExtension, {
    selector: (state: any) => state.block?.id as string | undefined,
  });
  const isColumnExtendButton = !!className?.includes('bn-extend-button-add-remove-columns');
  const isRowExtendButton = !!className?.includes('bn-extend-button-add-remove-rows');
  const [renderVersion, setRenderVersion] = useState(0);
  const buttonRef = useRef<HTMLButtonElement | null>(null);

  useLayoutEffect(() => {
    if ((!isColumnExtendButton && !isRowExtendButton) || !tableBlockId) {
      return;
    }

    const dom = getTableBlockElements(tableBlockId);
    if (!dom) return;

    const scrollContainer = findHorizontalScrollContainer(dom.tableWrapper);

    let frame = 0;
    const scheduleUpdate = () => {
      cancelAnimationFrame(frame);
      frame = requestAnimationFrame(() => {
        setRenderVersion((value) => value + 1);
      });
    };

    scrollContainer?.addEventListener('scroll', scheduleUpdate, true);
    window.addEventListener('resize', scheduleUpdate);

    return () => {
      cancelAnimationFrame(frame);
      scrollContainer?.removeEventListener('scroll', scheduleUpdate, true);
      window.removeEventListener('resize', scheduleUpdate);
    };
  }, [isColumnExtendButton, isRowExtendButton, tableBlockId]);

  void renderVersion;

  if (isColumnExtendButton && shouldHideColumnExtendButton(tableBlockId)) {
    return null;
  }

  const rowExtendMetrics = isRowExtendButton ? getRowExtendButtonMetrics(tableBlockId) : null;
  const buttonStyle = rowExtendMetrics
    ? ({
        '--table-row-extend-width': `${rowExtendMetrics.width}px`,
        alignSelf: 'flex-start',
      } as React.CSSProperties)
    : undefined;

  return (
    <button ref={buttonRef} className={className} onClick={onClick} onMouseDown={onMouseDown} type="button" style={buttonStyle}>
      {children}
    </button>
  );
};

// ==================== Drag Handle Menu ====================

// Preset color definitions — Notion exact measured colors
export const COLORS: Record<string, {
  text: string;
  background: string;
  textBorder: string;
  bgBorder: string;
}> = {
  gray:    { text: '#7d7a75', background: '#f0efed', textBorder: 'rgba(28,19,1,0.11)',  bgBorder: 'rgba(28,19,1,0.11)' },
  brown:   { text: '#9f765a', background: '#f5ede9', textBorder: 'rgba(127,51,0,0.157)', bgBorder: 'rgba(127,51,0,0.157)' },
  red:     { text: '#cf5148', background: '#fce9e7', textBorder: 'rgba(206,24,0,0.165)', bgBorder: 'rgba(206,24,0,0.165)' },
  orange:  { text: '#d27b2d', background: '#fbebde', textBorder: 'rgba(196,88,0,0.204)', bgBorder: 'rgba(196,88,0,0.204)' },
  yellow:  { text: '#cb9434', background: '#f9f3dc', textBorder: 'rgba(209,156,0,0.282)', bgBorder: 'rgba(209,156,0,0.282)' },
  green:   { text: '#50946e', background: '#e8f1ec', textBorder: 'rgba(0,96,38,0.157)',  bgBorder: 'rgba(0,96,38,0.157)' },
  blue:    { text: '#387dc9', background: '#e5f2fc', textBorder: 'rgba(0,118,217,0.204)', bgBorder: 'rgba(0,118,217,0.204)' },
  purple:  { text: '#9a6bb4', background: '#f3ebf9', textBorder: 'rgba(92,0,163,0.14)',  bgBorder: 'rgba(92,0,163,0.14)' },
  pink:    { text: '#c14c8a', background: '#fae9f1', textBorder: 'rgba(183,0,78,0.153)', bgBorder: 'rgba(183,0,78,0.153)' },
};

// Chinese color names for display
export const COLOR_NAMES: Record<string, string> = {
  gray: '灰色', brown: '棕色', red: '红色', orange: '橙色',
  yellow: '黄色', green: '绿色', blue: '蓝色', purple: '紫色', pink: '粉色',
};

// Block types available for "Turn into" conversion
interface TurnIntoOption {
  type: string;
  label: string;
  props?: Record<string, any>;
  iconPath: string; // Notion SVG path
}

const TURN_INTO_OPTIONS: TurnIntoOption[] = [
  { type: 'paragraph', label: '文本', iconPath: 'M4.875 4.825c0-.345.28-.625.625-.625h9c.345 0 .625.28.625.625v1.8a.625.625 0 1 1-1.25 0V5.45h-3.25v9.1h.725a.625.625 0 1 1 0 1.25h-2.7a.625.625 0 1 1 0-1.25h.725v-9.1h-3.25v1.175a.625.625 0 1 1-1.25 0z' },
  { type: 'heading', label: '标题 1', props: { level: 1 }, iconPath: 'M4.1 4.825a.625.625 0 0 0-1.25 0v10.35a.625.625 0 0 0 1.25 0V10.4h6.4v4.775a.625.625 0 0 0 1.25 0V4.825a.625.625 0 1 0-1.25 0V9.15H4.1zM17.074 8.45a.6.6 0 0 1 .073.362q.003.03.003.063v6.3a.625.625 0 1 1-1.25 0V9.802l-1.55.846a.625.625 0 1 1-.6-1.098l2.476-1.35a.625.625 0 0 1 .848.25' },
  { type: 'heading', label: '标题 2', props: { level: 2 }, iconPath: 'M3.65 4.825a.625.625 0 1 0-1.25 0v10.35a.625.625 0 0 0 1.25 0V10.4h6.4v4.775a.625.625 0 0 0 1.25 0V4.825a.625.625 0 1 0-1.25 0V9.15h-6.4zm10.104 5.164c.19-.457.722-.84 1.394-.84.89 0 1.48.627 1.48 1.238 0 .271-.104.53-.302.746l-3.837 3.585a.625.625 0 0 0 .427 1.082h4.5a.625.625 0 1 0 0-1.25H14.5l2.695-2.518.027-.028c.406-.43.657-.994.657-1.617 0-1.44-1.299-2.488-2.731-2.488-1.128 0-2.145.643-2.548 1.608a.625.625 0 0 0 1.154.482' },
  { type: 'heading', label: '标题 3', props: { level: 3 }, iconPath: 'M2.877 4.2c.346 0 .625.28.625.625V9.15h6.4V4.825a.625.625 0 0 1 1.25 0v10.35a.625.625 0 0 1-1.25 0V10.4h-6.4v4.775a.625.625 0 0 1-1.25 0V4.825c0-.345.28-.625.625-.625M14.93 9.37c-.692 0-1.183.34-1.341.671a.625.625 0 1 1-1.128-.539c.416-.87 1.422-1.382 2.47-1.382.686 0 1.33.212 1.818.584.487.373.843.932.843 1.598 0 .629-.316 1.162-.76 1.533l.024.018c.515.389.892.972.892 1.669 0 .696-.377 1.28-.892 1.668s-1.198.61-1.926.61c-1.1 0-2.143-.514-2.599-1.389a.625.625 0 0 1 1.109-.578c.187.36.728.717 1.49.717.482 0 .895-.148 1.174-.358s.394-.453.394-.67-.116-.46-.394-.67c-.28-.21-.692-.358-1.174-.358h-.461a.625.625 0 0 1 0-1.25h.357a1 1 0 0 1 .104-.01c.437 0 .81-.135 1.06-.326s.351-.41.351-.605-.101-.415-.351-.606-.623-.327-1.06-.327' },
  { type: 'heading', label: '标题 4', props: { level: 4 }, iconPath: 'M15.43 8.22c.663-.622 1.779-.162 1.779.776v3.644h.513a.625.625 0 0 1 0 1.25h-.513v1.329a.625.625 0 0 1-1.25 0v-1.33H12.75a.625.625 0 0 1-.625-.624v-.008a.55.55 0 0 1 .092-.347l3.072-4.524.01-.015.027-.039.02-.025.02-.026.012-.011zm-1.7 4.42h2.229V9.357zM10.527 4.2c.345 0 .625.28.625.625v4.94l.001.01v5.4a.626.626 0 0 1-1.25 0V10.4h-6.4v4.775a.626.626 0 0 1-1.251 0V4.825a.626.626 0 0 1 1.25 0V9.15h6.4V4.825c0-.345.28-.625.625-.625' },
  { type: 'heading', label: '折叠标题 1', props: { level: 1, isToggleable: true }, iconPath: 'M7.085 5.4a.577.577 0 1 0-1.154 0v9.2a.577.577 0 1 0 1.154 0v-4.223h5.646V14.6a.577.577 0 1 0 1.154 0V5.4a.577.577 0 0 0-1.154 0v3.823H7.085zm11.506 3.225a.55.55 0 0 1 .064.32l.003.055v5.6a.55.55 0 1 1-1.1 0V9.815l-1.386.756a.55.55 0 1 1-.527-.966l2.2-1.2a.55.55 0 0 1 .746.22M.961 11.14c0 .455.496.735.886.502l1.9-1.14a.585.585 0 0 0 0-1.003l-1.9-1.14a.585.585 0 0 0-.886.5z' },
  { type: 'heading', label: '折叠标题 2', props: { level: 2, isToggleable: true }, iconPath: 'M7.085 5.4a.577.577 0 0 0-1.154 0v9.2a.577.577 0 1 0 1.154 0v-4.223h5.646V14.6a.577.577 0 1 0 1.154 0V5.4a.577.577 0 0 0-1.154 0v3.823H7.085zm8.955 4.588c.17-.409.645-.75 1.244-.75.793 0 1.322.559 1.322 1.106a.98.98 0 0 1-.271.667l-3.41 3.187a.55.55 0 0 0 .375.952h4a.55.55 0 1 0 0-1.1h-2.606l2.406-2.248.024-.024a2.08 2.08 0 0 0 .582-1.434c0-1.277-1.151-2.206-2.422-2.206-1 0-1.902.57-2.26 1.426a.55.55 0 1 0 1.016.424M.961 11.14c0 .455.496.735.886.502l1.9-1.14a.585.585 0 0 0 0-1.003l-1.9-1.14a.585.585 0 0 0-.886.5z' },
  { type: 'heading', label: '折叠标题 3', props: { level: 3, isToggleable: true }, iconPath: 'M6.508 4.823c.318 0 .577.258.577.577v3.823h5.645V5.4a.577.577 0 0 1 1.154 0v9.2a.577.577 0 1 1-1.154 0v-4.223H7.086V14.6a.577.577 0 1 1-1.154 0V5.4c0-.319.258-.577.577-.577m10.775 4.415c-.644 0-1.105.316-1.256.631a.55.55 0 1 1-.992-.474c.377-.79 1.292-1.257 2.248-1.257.626 0 1.214.193 1.657.532s.765.846.765 1.45c0 .58-.297 1.072-.715 1.41l.05.036c.468.353.81.883.81 1.514 0 .63-.342 1.16-.81 1.514-.47.354-1.093.556-1.757.556-1.005 0-1.953-.47-2.368-1.264a.55.55 0 1 1 .976-.508c.178.341.685.672 1.392.672.448 0 .833-.138 1.094-.334.26-.197.372-.427.372-.636s-.111-.44-.372-.636c-.26-.196-.646-.334-1.094-.334h-.424a.55.55 0 0 1 0-1.1h.33a1 1 0 0 1 .094-.008c.406 0 .754-.127.989-.306.234-.18.333-.388.333-.576s-.099-.397-.333-.576c-.235-.18-.583-.306-.99-.306M.962 11.14c0 .455.495.735.885.502l1.9-1.14a.585.585 0 0 0 0-1.003l-1.9-1.14a.585.585 0 0 0-.885.5z' },
  { type: 'heading', label: '折叠标题 4', props: { level: 4, isToggleable: true }, iconPath: 'M15.43 8.22c.663-.622 1.779-.162 1.779.776v3.644h.513a.625.625 0 0 1 0 1.25h-.513v1.329a.625.625 0 0 1-1.25 0v-1.33H12.75a.625.625 0 0 1-.625-.624v-.008a.55.55 0 0 1 .092-.347l3.072-4.524.01-.015.027-.039.02-.025.02-.026.012-.011zm-1.7 4.42h2.229V9.357zM10.527 4.2c.345 0 .625.28.625.625v4.94l.001.01v5.4a.626.626 0 0 1-1.25 0V10.4h-6.4v4.775a.626.626 0 0 1-1.251 0V4.825a.626.626 0 0 1 1.25 0V9.15h6.4V4.825c0-.345.28-.625.625-.625' },
  { type: 'mark', label: '强调', props: { color: 'blue' }, iconPath: 'M4.75 3.75A1 1 0 0 0 3.75 4.75v10.5a1 1 0 0 0 1 1h8.5a1 1 0 0 0 1-1V4.75a1 1 0 0 0-1-1zm0 1.25H6v9.5H4.75zm3.5 2.125a.625.625 0 1 1 0-1.25h3.5a.625.625 0 1 1 0 1.25zm0 3a.625.625 0 1 1 0-1.25h2.75a.625.625 0 1 1 0 1.25z' },
  { type: 'quote', label: '引用', iconPath: 'M15.796 4.971a5.067 5.067 0 0 0-5.067 5.067v.635a4.433 4.433 0 0 0 4.433 4.433 3.164 3.164 0 1 0-3.11-3.75 3.2 3.2 0 0 1-.073-.683v-.635a3.817 3.817 0 0 1 3.817-3.817h.635a.625.625 0 1 0 0-1.25zm-9.054 0a5.067 5.067 0 0 0-5.067 5.068v.634a4.433 4.433 0 0 0 4.433 4.433 3.164 3.164 0 1 0-3.11-3.75 3.2 3.2 0 0 1-.073-.683v-.634A3.817 3.817 0 0 1 6.742 6.22h.635a.625.625 0 1 0 0-1.25z' },
  { type: 'codeBlock', label: '代码块', iconPath: 'M12.6 3.172a.625.625 0 0 0-1.201-.344l-4 14a.625.625 0 0 0 1.202.344zM5.842 5.158a.625.625 0 0 1 0 .884L1.884 10l3.958 3.958a.625.625 0 0 1-.884.884l-4.4-4.4a.625.625 0 0 1 0-.884l4.4-4.4a.625.625 0 0 1 .884 0m8.316 0a.625.625 0 0 1 .884 0l4.4 4.4a.625.625 0 0 1 0 .884l-4.4 4.4a.625.625 0 0 1-.884-.884L18.116 10l-3.958-3.958a.625.625 0 0 1 0-.884' },
  { type: 'bulletListItem', label: '无序列表', iconPath: 'M4.809 12.75a1.25 1.25 0 1 1 0 2.5 1.25 1.25 0 0 1 0-2.5M16 13.375a.625.625 0 1 1 0 1.25H8.5a.625.625 0 0 1 0-1.25zM4.809 4.75a1.25 1.25 0 1 1 0 2.5 1.25 1.25 0 0 1 0-2.5M16 5.375a.625.625 0 1 1 0 1.25H8.5a.625.625 0 0 1 0-1.25z' },
  { type: 'numberedListItem', label: '有序列表', iconPath: 'M5.088 3.026a.55.55 0 0 1 .27.474v4a.55.55 0 0 1-1.1 0V4.435l-.24.134a.55.55 0 1 1-.535-.962l1.059-.588a.55.55 0 0 1 .546.007M8.5 5.375a.625.625 0 1 0 0 1.25H16a.625.625 0 1 0 0-1.25zm0 8a.625.625 0 0 0 0 1.25H16a.625.625 0 1 0 0-1.25zM6 16.55H3.5a.55.55 0 0 1-.417-.908l1.923-2.24a.7.7 0 0 0 .166-.45.335.335 0 0 0-.266-.327l-.164-.035a.6.6 0 0 0-.245.004l-.03.007a.57.57 0 0 0-.426.44.55.55 0 1 1-1.08-.206 1.67 1.67 0 0 1 1.248-1.304l.029-.007c.24-.058.49-.061.732-.01l.164.035c.664.14 1.138.726 1.138 1.404 0 .427-.153.84-.432 1.165L4.697 15.45H6a.55.55 0 0 1 0 1.1' },
];

// Block types that are NOT convertible (custom blocks, media, etc.)
const NON_CONVERTIBLE_TYPES = new Set([
  'image', 'video', 'audio', 'file', 'table', 'divider',
  'pageReference', 'bookmark', 'subpage', 'emoji', 'page_break',
  'check_list', 'toggle_list',
]);

// Icon components for menu items — exact Notion SVG paths
const ChevronRightIcon: React.FC = () => (
  <svg width="10" height="10" viewBox="0 0 10 10" fill="none">
    <path d="M3.5 1.5L7 5L3.5 8.5" stroke="currentColor" strokeWidth="1.2" strokeLinecap="round" strokeLinejoin="round" />
  </svg>
);

// Notion "Turn into" icon (swap arrows)
const TurnIntoIcon: React.FC = () => (
  <svg width="20" height="20" viewBox="0 0 20 20" fill="currentColor">
    <path d="M6.475 3.125a.625.625 0 1 0 0 1.25h7.975c.65 0 1.175.526 1.175 1.175v6.057l-1.408-1.408a.625.625 0 1 0-.884.884l2.475 2.475a.625.625 0 0 0 .884 0l2.475-2.475a.625.625 0 0 0-.884-.884l-1.408 1.408V5.55a2.425 2.425 0 0 0-2.425-2.425zM3.308 6.442a.625.625 0 0 1 .884 0l2.475 2.475a.625.625 0 1 1-.884.884L4.375 8.393v6.057c0 .649.526 1.175 1.175 1.175h7.975a.625.625 0 0 1 0 1.25H5.55a2.425 2.425 0 0 1-2.425-2.425V8.393L1.717 9.801a.625.625 0 1 1-.884-.884z" />
  </svg>
);

// Notion "Color" icon (paint roller)
const ColorIcon: React.FC = () => (
  <svg width="20" height="20" viewBox="0 0 20 20" fill="currentColor">
    <path d="M5.606 2.669a1.55 1.55 0 0 0-1.55 1.55v.379l-.068-.004h-.694a.55.55 0 0 0 0 1.1h.694l.068-.004v.379c0 .856.694 1.55 1.55 1.55h8.788a1.55 1.55 0 0 0 1.55-1.55v-.375h.3c.207 0 .375.168.375.375v2.023a.375.375 0 0 1-.375.375h-5.319c-.815 0-1.475.66-1.475 1.475v.592a1.55 1.55 0 0 0-1.462 1.547v3.7c0 .856.694 1.55 1.55 1.55h.925a1.55 1.55 0 0 0 1.55-1.55v-3.7a1.55 1.55 0 0 0-1.463-1.547v-.592c0-.207.168-.375.375-.375h5.319c.814 0 1.475-.66 1.475-1.475V6.069c0-.815-.66-1.475-1.475-1.475h-.3v-.375a1.55 1.55 0 0 0-1.55-1.55zm-.3 1.55a.3.3 0 0 1 .3-.3h8.788a.3.3 0 0 1 .3.3v1.85a.3.3 0 0 1-.3.3H5.606a.3.3 0 0 1-.3-.3zm3.932 7.862a.3.3 0 0 1 .3-.3h.925a.3.3 0 0 1 .3.3v3.7a.3.3 0 0 1-.3.3h-.925a.3.3 0 0 1-.3-.3z" />
  </svg>
);

const FitWidthIcon: React.FC = () => (
  <svg width="20" height="20" viewBox="0 0 20 20" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
    <path d="M3.5 5.5v9" />
    <path d="M16.5 5.5v9" />
    <path d="M7 10h6" />
    <path d="M9 8l-2 2 2 2" />
    <path d="M11 8l2 2-2 2" />
  </svg>
);

const EditIconMenuIcon: React.FC = () => (
  <svg width="20" height="20" viewBox="0 0 20 20" fill="none" stroke="currentColor" strokeWidth="1.55" strokeLinecap="round" strokeLinejoin="round">
    <circle cx="10" cy="10" r="7.35" />
    <path d="M7.35 8.35h.01" />
    <path d="M12.65 8.35h.01" />
    <path d="M7.45 12.15c.62.82 1.47 1.23 2.55 1.23s1.93-.41 2.55-1.23" />
  </svg>
);

const DatabaseLockIcon: React.FC = () => (
  <svg width="20" height="20" viewBox="0 0 20 20" fill="none" stroke="currentColor" strokeWidth="1.55" strokeLinecap="round" strokeLinejoin="round">
    <rect x="3.25" y="8.25" width="9.5" height="8" rx="1.5" />
    <path d="M5.5 8.25V6a3.5 3.5 0 0 1 6.56-1.7" />
    <path d="M13.5 4.55c.86 0 1.55.7 1.55 1.55v2.15" />
  </svg>
);

// Notion "Copy link" icon (chain link)
const LinkIcon: React.FC = () => (
  <svg width="20" height="20" viewBox="0 0 20 20" fill="currentColor">
    <path d="M10.61 3.61a3.776 3.776 0 0 1 5.34 0l.367.368a3.776 3.776 0 0 1 0 5.34l-1.852 1.853a.625.625 0 1 1-.884-.884l1.853-1.853a2.526 2.526 0 0 0 0-3.572l-.368-.367a2.526 2.526 0 0 0-3.572 0L9.641 6.347a.625.625 0 1 1-.883-.883z" />
    <path d="M12.98 6.949a.625.625 0 0 1 0 .884L7.53 13.28a.625.625 0 0 1-.884-.884l5.448-5.448a.625.625 0 0 1 .884 0" />
    <path d="M6.348 8.757a.625.625 0 0 1 0 .884l-1.853 1.853a2.526 2.526 0 0 0 0 3.572l.367.367a2.525 2.525 0 0 0 3.572 0l1.853-1.852a.625.625 0 1 1 .884.883l-1.853 1.853a3.776 3.776 0 0 1-5.34 0l-.367-.367a3.776 3.776 0 0 1 0-5.34l1.853-1.853a.625.625 0 0 1 .884 0" />
  </svg>
);

const DownloadIcon: React.FC = () => (
  <svg width="20" height="20" viewBox="0 0 20 20" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
    <path d="M10 3.25v8.5" />
    <path d="M6.75 8.75 10 12l3.25-3.25" />
    <path d="M4 15.5h12" />
  </svg>
);

// Notion "Duplicate" icon (two overlapping squares)
const DuplicateIcon: React.FC = () => (
  <svg width="20" height="20" viewBox="0 0 20 20" fill="currentColor">
    <path d="M4.5 2.375A2.125 2.125 0 0 0 2.375 4.5V12c0 1.174.951 2.125 2.125 2.125h1.625v1.625c0 1.174.951 2.125 2.125 2.125h7.5a2.125 2.125 0 0 0 2.125-2.125v-7.5a2.125 2.125 0 0 0-2.125-2.125h-1.625V4.5A2.125 2.125 0 0 0 12 2.375zm8.375 3.75H8.25A2.125 2.125 0 0 0 6.125 8.25v4.625H4.5A.875.875 0 0 1 3.625 12V4.5c0-.483.392-.875.875-.875H12c.483 0 .875.392.875.875zm-5.5 2.125c0-.483.392-.875.875-.875h7.5c.483 0 .875.392.875.875v7.5a.875.875 0 0 1-.875.875h-7.5a.875.875 0 0 1-.875-.875z" />
  </svg>
);

const TodoIcon: React.FC = () => (
  <svg width="20" height="20" viewBox="0 0 20 20" fill="none" stroke="currentColor" strokeWidth="1.45" strokeLinecap="round" strokeLinejoin="round">
    <rect x="2.75" y="4.25" width="5" height="5" rx="1" />
    <path d="m3.5 11.75 1.35 1.35L7.4 10.55" />
    <path d="M10.5 5h6.25M10.5 10h6.25M10.5 15h6.25" />
  </svg>
);

const TodayTodoIcon: React.FC = () => (
  <svg width="20" height="20" viewBox="0 0 20 20" fill="none" stroke="currentColor" strokeWidth="1.45" strokeLinecap="round" strokeLinejoin="round">
    <rect x="2.75" y="3.75" width="14.5" height="13.5" rx="1.75" />
    <path d="M6.25 2.25v3M13.75 2.25v3M2.75 7h14.5" />
    <path d="M10 10v4M8 12h4" />
  </svg>
);

// Notion "Delete" icon (trash can)
const TrashIcon: React.FC = () => (
  <svg width="20" height="20" viewBox="0 0 20 20" fill="currentColor">
    <path d="M8.806 8.505a.55.55 0 0 0-1.1 0v5.979a.55.55 0 1 0 1.1 0zm3.488 0a.55.55 0 0 0-1.1 0v5.979a.55.55 0 1 0 1.1 0z" />
    <path d="M6.386 3.925v1.464H3.523a.625.625 0 1 0 0 1.25h.897l.393 8.646A2.425 2.425 0 0 0 7.236 17.6h5.528a2.425 2.425 0 0 0 2.422-2.315l.393-8.646h.898a.625.625 0 1 0 0-1.25h-2.863V3.925c0-.842-.683-1.525-1.525-1.525H7.91c-.842 0-1.524.683-1.524 1.525M7.91 3.65h4.18c.15 0 .274.123.274.275v1.464H7.636V3.925c0-.152.123-.275.274-.275m-.9 2.99h7.318l-.39 8.588a1.175 1.175 0 0 1-1.174 1.122H7.236a1.175 1.175 0 0 1-1.174-1.122l-.39-8.589z" />
  </svg>
);

// Helper: get the currently hovered block ID from the side menu
// Recursively find a block by ID, including nested children (e.g. blocks inside columns).
// editor.document only contains top-level blocks; column children are nested deeper.
export function findBlockDeep(document: any[], blockId: string): any {
  for (const block of document) {
    if (block.id === blockId) return block;
    if (block.children?.length) {
      const found = findBlockDeep(block.children, blockId);
      if (found) return found;
    }
  }
  return undefined;
}

const PERMANENT_BLOCK_ANCHOR_PREFIX = 'akb_';

function isPermanentBlockAnchorId(blockId: string | null | undefined): blockId is string {
  return typeof blockId === 'string' && blockId.startsWith(PERMANENT_BLOCK_ANCHOR_PREFIX);
}

function createPermanentBlockAnchorId(): string {
  const randomId = globalThis.crypto?.randomUUID?.()
    || `${Date.now().toString(36)}${Math.random().toString(36).slice(2)}`;
  return `${PERMANENT_BLOCK_ANCHOR_PREFIX}${randomId.replace(/-/g, '')}`;
}

function findPmBlockById(editor: any, blockId: string): { node: any; posBeforeNode: number } | null {
  const doc = editor?._tiptapEditor?.state?.doc || editor?.prosemirrorView?.state?.doc;
  if (!doc?.firstChild) return null;

  let result: { node: any; posBeforeNode: number } | null = null;
  doc.firstChild.descendants((node: any, pos: number) => {
    if (result) return false;
    if (!node.type?.isInGroup?.('bnBlock') || node.attrs?.id !== blockId) return true;
    result = { node, posBeforeNode: pos + 1 };
    return false;
  });
  return result;
}

function setPermanentBlockAnchorId(editor: any, blockId: string): string | null {
  if (isPermanentBlockAnchorId(blockId)) return blockId;

  const pmView = editor?.prosemirrorView || editor?._tiptapEditor?.view;
  if (!pmView) return null;

  let anchorId = createPermanentBlockAnchorId();
  while (findBlockDeep(editor.document || [], anchorId) || findPmBlockById(editor, anchorId)) {
    anchorId = createPermanentBlockAnchorId();
  }

  const blockInfo = findPmBlockById(editor, blockId);
  if (!blockInfo) return null;

  const tr = pmView.state.tr.setNodeMarkup(
    blockInfo.posBeforeNode,
    blockInfo.node.type,
    { ...blockInfo.node.attrs, id: anchorId },
    blockInfo.node.marks,
  );
  moveToggleState(editor, blockId, anchorId);
  pmView.dispatch(tr);
  return anchorId;
}

function getDragHandleBlockId(): string | null {
  if (syntheticDragHandleTarget) return syntheticDragHandleTarget.blockId;

  const allHandles = document.querySelectorAll('[aria-label="打开菜单"]');
  for (const h of allHandles) {
    if ((h as HTMLElement).closest('[data-sync-source-menu="true"]')) continue;
    const r = h.getBoundingClientRect();
    if (r.width > 0 && r.height > 0) {
      const wrapper = h.closest('[data-floating-ui-focusable]');
      if (!wrapper) continue;
      const wrapperRect = wrapper.getBoundingClientRect();
      const elements = document.elementsFromPoint(wrapperRect.right + 20, wrapperRect.top + 2);
      for (const el of elements) {
        const blockOuter = (el as HTMLElement).closest('.bn-block-outer');
        if (blockOuter) {
          const syncOuter = getInactiveSyncedBlockOuter(blockOuter);
          const targetOuter = syncOuter || blockOuter;
          const bc = targetOuter.querySelector('[data-node-type="blockContainer"]') || targetOuter;
          return bc.getAttribute('data-id') || targetOuter.getAttribute('data-id') || null;
        }
      }
    }
  }
  return null;
}

function getBlockOuterById(blockId: string | null): Element | null {
  if (!blockId) return null;
  return document
    .querySelector(`.bn-block[data-id="${CSS.escape(blockId)}"]`)
    ?.closest('.bn-block-outer') || null;
}

function getDragHandleLinkBlockId(): string | null {
  const blockId = getDragHandleBlockId();
  const blockOuter = getBlockOuterById(blockId);
  const syncOuter = findSyncedBlockOuter(blockOuter);
  if (syncOuter) {
    const syncBlockId = getBlockIdFromOuter(syncOuter);
    if (syncBlockId) return syncBlockId;
  }
  return blockId;
}

function getTableBlockElements(blockId: string): {
  tableBlock: HTMLElement;
  tableWrapper: HTMLElement;
  tableEl: HTMLTableElement;
  cols: HTMLElement[];
} | null {
  const escapedId = typeof CSS !== 'undefined' && typeof CSS.escape === 'function'
    ? CSS.escape(blockId)
    : blockId.replace(/"/g, '\\"');
  const blockRoot = document.querySelector(`[data-id="${escapedId}"]`) as HTMLElement | null;
  if (!blockRoot) return null;

  const tableBlock = (blockRoot.matches('[data-content-type="table"]')
    ? blockRoot
    : blockRoot.querySelector('[data-content-type="table"]')) as HTMLElement | null;
  if (!tableBlock) return null;

  const tableEl = tableBlock.querySelector('table') as HTMLTableElement | null;
  if (!tableEl) return null;

  const tableWrapper = tableBlock.querySelector('.tableWrapper') as HTMLElement | null;
  if (!tableWrapper) return null;

  const cols = Array.from(tableEl.querySelectorAll('colgroup col')) as HTMLElement[];
  if (cols.length === 0) return null;

  return { tableBlock, tableWrapper, tableEl, cols };
}

function getTableContentViewportWidth(tableWrapper: HTMLElement): number {
  const computedStyle = window.getComputedStyle(tableWrapper);
  const paddingLeft = parseFloat(computedStyle.paddingLeft || '0') || 0;
  const paddingRight = parseFloat(computedStyle.paddingRight || '0') || 0;
  return Math.max(0, Math.round(tableWrapper.clientWidth - paddingLeft - paddingRight));
}

function findHorizontalScrollContainer(start: HTMLElement): HTMLElement | null {
  let current: HTMLElement | null = start;
  while (current) {
    if (current.scrollWidth - current.clientWidth > 0.5) {
      return current;
    }
    current = current.parentElement;
  }
  return null;
}

function shouldHideColumnExtendButton(tableBlockId: string | undefined): boolean {
  if (!tableBlockId) return false;

  const dom = getTableBlockElements(tableBlockId);
  if (!dom) return false;

  const scrollContainer = findHorizontalScrollContainer(dom.tableWrapper);
  if (scrollContainer) {
    const hasHorizontalOverflow = scrollContainer.scrollWidth - scrollContainer.clientWidth > 0.5;
    const scrolledToEnd = scrollContainer.scrollLeft + scrollContainer.clientWidth >= scrollContainer.scrollWidth - 0.5;
    return hasHorizontalOverflow && !scrolledToEnd;
  }

  const viewportWidth = getTableContentViewportWidth(dom.tableWrapper);
  const tableWidth = dom.tableEl.getBoundingClientRect().width;
  return tableWidth - viewportWidth > 0.5;
}

function getRowExtendButtonMetrics(tableBlockId: string | undefined): { width: number; offsetX: number } | null {
  if (!tableBlockId) return null;

  const dom = getTableBlockElements(tableBlockId);
  if (!dom) return null;

  const scrollContainer = findHorizontalScrollContainer(dom.tableWrapper);
  const viewportWidth = getTableContentViewportWidth(dom.tableWrapper);
  const scrollViewportWidth = scrollContainer ? scrollContainer.clientWidth : viewportWidth;
  const tableWidth = dom.tableEl.getBoundingClientRect().width;
  const width = Math.max(0, Math.round(Math.min(tableWidth, viewportWidth, scrollViewportWidth)));
  const offsetX = Math.round(dom.tableWrapper.scrollLeft || 0);

  return { width, offsetX };
}

function distributeWidthsToTarget(currentWidths: number[], targetWidth: number, minWidth = 48): number[] {
  const widths = currentWidths.map((width) => Math.max(minWidth, Math.round(width)));
  const colCount = widths.length;
  if (colCount === 0) return widths;

  const safeTargetWidth = Math.max(targetWidth, minWidth * colCount);
  let delta = safeTargetWidth - widths.reduce((sum, width) => sum + width, 0);

  if (delta > 0) {
    const base = Math.floor(delta / colCount);
    const remainder = delta % colCount;
    return widths.map((width, index) => width + base + (index < remainder ? 1 : 0));
  }

  if (delta === 0) {
    return widths;
  }

  let reduceNeeded = -delta;
  const adjustable = new Set(widths.map((_, index) => index));

  while (reduceNeeded > 0 && adjustable.size > 0) {
    const indices = Array.from(adjustable);
    const base = Math.floor(reduceNeeded / indices.length);
    const remainder = reduceNeeded % indices.length;
    let changed = false;

    indices.forEach((index, order) => {
      const desiredReduction = base + (order < remainder ? 1 : 0);
      if (desiredReduction <= 0) return;

      const allowedReduction = widths[index] - minWidth;
      const appliedReduction = Math.min(allowedReduction, desiredReduction);
      if (appliedReduction <= 0) {
        adjustable.delete(index);
        return;
      }

      widths[index] -= appliedReduction;
      reduceNeeded -= appliedReduction;
      changed = true;

      if (widths[index] <= minWidth) {
        adjustable.delete(index);
      }
    });

    if (!changed) break;
  }

  if (reduceNeeded > 0) {
    return Array(colCount).fill(minWidth);
  }

  return widths;
}

// Submenu boundary detection — flips left/right and clamps top/bottom
function SubmenuContainer({ className, children }: { className?: string; children: ReactNode }) {
  const ref = useRef<HTMLDivElement>(null);

  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;

    // Reset inline styles so we can re-measure from CSS defaults
    el.style.left = '';
    el.style.right = '';
    el.style.marginLeft = '';
    el.style.marginRight = '';
    el.style.top = '';

    // Force reflow to get accurate rect after reset
    // eslint-disable-next-line @typescript-eslint/no-unused-expressions
    el.offsetHeight;

    const rect = el.getBoundingClientRect();
    const vw = window.innerWidth;
    const vh = window.innerHeight;
    const gap = 8;

    // Right overflow → flip to left side of parent
    if (rect.right > vw - gap) {
      el.style.left = 'auto';
      el.style.right = '100%';
      el.style.marginLeft = '0';
      el.style.marginRight = '2px';
    }

    // Bottom overflow → shift up
    if (rect.bottom > vh - gap) {
      const overflow = rect.bottom - vh + gap;
      el.style.top = `${-4 - overflow}px`;
    }
  });

  return (
    <div ref={ref} className={className}>
      {children}
    </div>
  );
}

// Turn Into Submenu
function TurnIntoSubmenu({ onClose }: { onClose: () => void }) {
  const editor = useBlockNoteEditor();
  const blockId = getDragHandleBlockId();
  const currentBlock = blockId ? findBlockDeep(editor.document, blockId) : null;

  // Determine if current block type is convertible
  const isConvertible = currentBlock ? !NON_CONVERTIBLE_TYPES.has(currentBlock.type) : false;

  if (!isConvertible) {
    return (
      <SubmenuContainer className="drag-handle-submenu">
        <div className="drag-handle-submenu-empty">当前块不支持转换</div>
      </SubmenuContainer>
    );
  }

  const handleClick = (option: TurnIntoOption) => {
    if (!blockId || !currentBlock) return;
    editor.updateBlock(blockId as any, {
      type: option.type as any,
      props: option.props as any,
    });
    onClose();
  };

  // Check if an option matches the current block type
  const isCurrentType = (option: TurnIntoOption) => {
    if (!currentBlock) return false;
    if (option.type !== currentBlock.type) return false;
    if (option.props?.level !== undefined && currentBlock.props?.level !== option.props.level) return false;
    // Distinguish toggle headings from regular headings
    if (option.props?.isToggleable !== undefined) {
      const currentToggleable = (currentBlock.props as any)?.isToggleable ?? false;
      if (currentToggleable !== option.props.isToggleable) return false;
    }
    return true;
  };

  return (
    <SubmenuContainer className="drag-handle-submenu">
      <div className="drag-handle-submenu-title">转换成</div>
      {TURN_INTO_OPTIONS.map((option, i) => (
        <div
          key={i}
          className={`drag-handle-submenu-item ${isCurrentType(option) ? 'current' : ''}`}
          onClick={() => handleClick(option)}
        >
          <span className="drag-handle-submenu-item-icon">
            <svg width="20" height="20" viewBox="0 0 20 20" fill="currentColor">
              <path d={option.iconPath} />
            </svg>
          </span>
          <span className="drag-handle-submenu-item-label">{option.label}</span>
          {isCurrentType(option) && <span className="drag-handle-check">✓</span>}
        </div>
      ))}
    </SubmenuContainer>
  );
}

// Color Submenu — Notion-style vertical list
/**
 * ColorListContent — shared color list UI for text & background colors.
 * Used by both the drag handle menu's ColorSubmenu and the table cell menu.
 */
export function ColorListContent({
  currentTextColor = 'default',
  currentBgColor = 'default',
  onTextColor,
  onBgColor,
  showTextColors = true,
  showBgColors = true,
}: {
  currentTextColor?: string;
  currentBgColor?: string;
  onTextColor: (color: string) => void;
  onBgColor: (color: string) => void;
  showTextColors?: boolean;
  showBgColors?: boolean;
}) {
  const defaultBorder = 'rgba(28,19,1,0.11)';

  return (
    <>
      {showTextColors && (
        <>
          <div className="color-list-section-title">文字颜色</div>
          <div
            className={`color-list-item ${currentTextColor === 'default' ? 'selected' : ''}`}
            onClick={() => onTextColor('default')}
          >
            <span className="color-list-swatch" style={{ color: '#2c2c2b', boxShadow: `inset 0 0 0 1px ${defaultBorder}` }}>A</span>
            <span className="color-list-label">默认文本</span>
            {currentTextColor === 'default' && <span className="drag-handle-check">✓</span>}
          </div>
          {Object.entries(COLORS).map(([name, color]) => (
            <div
              key={`text-${name}`}
              className={`color-list-item ${currentTextColor === name ? 'selected' : ''}`}
              onClick={() => onTextColor(name)}
            >
              <span className="color-list-swatch" style={{ color: color.text, boxShadow: `inset 0 0 0 1px ${color.textBorder}` }}>A</span>
              <span className="color-list-label">{COLOR_NAMES[name]}文本</span>
              {currentTextColor === name && <span className="drag-handle-check">✓</span>}
            </div>
          ))}
        </>
      )}
      {showTextColors && showBgColors && (
        <div className="color-list-divider" />
      )}
      {showBgColors && (
        <>
          <div className="color-list-section-title">背景颜色</div>
          <div
            className={`color-list-item ${currentBgColor === 'default' ? 'selected' : ''}`}
            onClick={() => onBgColor('default')}
          >
            <span className="color-list-swatch color-list-swatch-default" style={{ boxShadow: `inset 0 0 0 1px ${defaultBorder}` }} />
            <span className="color-list-label">默认背景</span>
            {currentBgColor === 'default' && <span className="drag-handle-check">✓</span>}
          </div>
          {Object.entries(COLORS).map(([name, color]) => (
            <div
              key={`bg-${name}`}
              className={`color-list-item ${currentBgColor === name ? 'selected' : ''}`}
              onClick={() => onBgColor(name)}
            >
              <span className="color-list-swatch" style={{ background: color.background, boxShadow: `inset 0 0 0 1px ${color.bgBorder}` }} />
              <span className="color-list-label">{COLOR_NAMES[name]}背景</span>
              {currentBgColor === name && <span className="drag-handle-check">✓</span>}
            </div>
          ))}
        </>
      )}
    </>
  );
}

function ColorSubmenu({ onClose }: { onClose: () => void }) {
  const editor = useBlockNoteEditor();
  const blockId = getDragHandleBlockId();
  const currentBlock = blockId ? findBlockDeep(editor.document, blockId) : null;
  const isMark = currentBlock?.type === 'mark';

  const currentTextColor = (currentBlock?.props as any)?.textColor || 'default';
  const currentBgColor = (currentBlock?.props as any)?.backgroundColor || 'default';
  const currentMarkColor = (currentBlock?.props as any)?.color || 'default';

  const handleMarkColor = (color: string) => {
    if (!blockId || !currentBlock) return;
    editor.updateBlock(blockId as any, {
      type: currentBlock.type as any,
      props: { color } as any,
    });
    onClose();
  };

  const handleTextColor = (color: string) => {
    if (!blockId || !currentBlock) return;
    if (isMark) {
      handleMarkColor(color);
      return;
    }
    editor.updateBlock(blockId as any, {
      type: currentBlock.type as any,
      props: { textColor: color } as any,
    });
    onClose();
  };

  const handleBgColor = (color: string) => {
    if (!blockId || !currentBlock) return;
    editor.updateBlock(blockId as any, {
      type: currentBlock.type as any,
      props: { backgroundColor: color } as any,
    });
    onClose();
  };

  return (
    <SubmenuContainer className="drag-handle-submenu color-submenu">
      <ColorListContent
        currentTextColor={isMark ? currentMarkColor : currentTextColor}
        currentBgColor={isMark ? currentMarkColor : currentBgColor}
        onTextColor={handleTextColor}
        onBgColor={isMark ? handleMarkColor : handleBgColor}
        showTextColors={!isMark}
        showBgColors
      />
    </SubmenuContainer>
  );
}

// Main Drag Handle Menu Content
function DragHandleMenuContent({ onClose }: { onClose: () => void }) {
  const editor = useBlockNoteEditor();
  const [activeSubmenu, setActiveSubmenu] = useState<'turn-into' | 'color' | null>(null);
  const [databaseLockOverride, setDatabaseLockOverride] = useState<boolean | null>(null);
  const submenuTimerRef = useRef<ReturnType<typeof setTimeout>>();

  const handleSubmenuEnter = useCallback((menu: 'turn-into' | 'color') => {
    clearTimeout(submenuTimerRef.current);
    setActiveSubmenu(menu);
  }, []);

  const handleSubmenuLeave = useCallback(() => {
    submenuTimerRef.current = setTimeout(() => setActiveSubmenu(null), 150);
  }, []);

  const blockId = getDragHandleBlockId();
  const currentBlock = blockId ? findBlockDeep(editor.document, blockId) : null;
  const pageContext = getEditorPageContext(editor);
  const assetIdentity = getEditorAssetIdentity(editor);
  const linkedPageId = currentBlock?.type === 'pageReference' || currentBlock?.type === 'subpage'
    ? String(currentBlock.props?.pageId || '')
    : '';
  const isDatabase = currentBlock?.type === 'database';
  const isTable = currentBlock?.type === 'table';
  const parsedDatabaseLocked = (() => {
    if (!isDatabase || !currentBlock) return false;
    const parsed = parseDatabaseMarkdown(currentBlock.props?.views || '');
    const activeView = parsed.views.find((view) => view.id === currentBlock.props?.viewId) || parsed.views[0];
    return !!activeView?.readonly;
  })();
  const isDatabaseLocked = databaseLockOverride ?? parsedDatabaseLocked;
  const currentProps = (currentBlock?.props || {}) as Record<string, any>;
  const isFileReference = currentBlock?.type === 'fileContent' && !!String(currentProps.path || '').trim();
  const isDownloadableAsset = ['file', 'image', 'video', 'audio'].includes(String(currentBlock?.type || '')) && !!String(currentProps.url || '').trim();
  const canDownloadBlock = isFileReference || isDownloadableAsset;

  useEffect(() => {
    setDatabaseLockOverride(null);
  }, [blockId, parsedDatabaseLocked]);

  const handleCopyLink = async () => {
    const linkBlockId = getDragHandleLinkBlockId();
    if (!linkBlockId) return;
    const permanentBlockId = setPermanentBlockAnchorId(editor, linkBlockId);
    if (!permanentBlockId) {
      showToast('拷贝失败');
      onClose();
      return;
    }
    const hash = `#${encodeURIComponent(permanentBlockId)}`;
    try {
      await navigator.clipboard.writeText(window.location.href.split('#')[0] + hash);
      showToast('已拷贝区块链接');
    } catch {
      showToast('拷贝失败');
    }
    onClose();
  };

  const handleAddLinkedPageAsTodo = async (today: boolean) => {
    if (!linkedPageId || !pageContext?.spaceSlug) return;
    try {
      const result = await personalApi.createTodo({
        today,
        link: {
          type: 'page',
          space_slug: pageContext.spaceSlug,
          page_id: linkedPageId,
        },
      });
      await usePersonalStore.getState().fetchOverview();
      showToast(result.created
        ? (today ? '已添加为今日待办' : '已添加为待办')
        : (today ? '该页面已在待办中，并设为今日' : '该页面已在待办中'));
    } catch (error: any) {
      showToast(error?.response?.data || '添加待办失败');
    } finally {
      onClose();
    }
  };

  const handleEditDatabaseIcon = () => {
    if (!blockId || !isDatabase) return;
    document.dispatchEvent(new CustomEvent('akdb-edit-database-icon', {
      detail: { blockId },
    }));
    onClose();
  };

  const handleToggleDatabaseLock = () => {
    if (!blockId || !isDatabase) return;
    setDatabaseLockOverride(!isDatabaseLocked);
    document.dispatchEvent(new CustomEvent('akdb-toggle-database-lock', {
      detail: { blockId },
    }));
  };

  const handleDuplicate = () => {
    if (!blockId) return;
    const block = findBlockDeep(editor.document, blockId);
    if (!block) return;
    const blockData = {
      type: block.type,
      props: { ...block.props },
      content: block.content,
      children: block.children,
    };
    editor.insertBlocks([blockData] as any, blockId as any, 'after');
    onClose();
  };

  const handleDownloadBlock = async () => {
    if (!currentBlock || !canDownloadBlock) return;
    if (isFileReference) {
      const filePath = String(currentProps.path || '').trim();
      const spaceSlug = assetIdentity?.spaceSlug || pageContext?.spaceSlug || '';
      onClose();
      if (!filePath || !spaceSlug) {
        showToast('无法下载文件');
        return;
      }
      try {
        await saveSpaceFileAs(spaceSlug, filePath);
      } catch (error) {
        console.error('download file reference failed', error);
        showToast('文件下载失败');
      }
      return;
    }

    const spaceSlug = assetIdentity?.spaceSlug || pageContext?.spaceSlug;
    const pageId = assetIdentity?.pageId || pageContext?.currentPageId;
    const preferredName = String(currentProps.name || currentProps.caption || '').trim();
    const downloaded = downloadEditorAsset(String(currentProps.url || ''), preferredName, spaceSlug, pageId);
    onClose();
    if (!downloaded) showToast('无法下载文件');
  };

  const handleDelete = async () => {
    if (!blockId) return;
    if (currentBlock?.type === 'database') {
      document.dispatchEvent(new CustomEvent('akdb-request-delete-database-block', {
        detail: { blockId },
      }));
      onClose();
      return;
    }
    await removeBlocksEnhanced(editor, [blockId]);
    onClose();
  };

  const isConvertible = (() => {
    return currentBlock ? !NON_CONVERTIBLE_TYPES.has(currentBlock.type) : false;
  })();

  const isBookmark = (() => {
    return currentBlock?.type === 'bookmark';
  })();

  const handleConvertToMention = () => {
    if (!blockId) return;
    const block = findBlockDeep(editor.document, blockId);
    if (!block || block.type !== 'bookmark') return;
    const url = (block as any).props?.url || '';
    if (!url) return;

    const MENTION_PREFIX = '​​';
    const mentionContent = [
      { type: 'link', href: url, content: [{ type: 'text', text: MENTION_PREFIX + url, styles: {} }] }
    ];
    editor.updateBlock(block, { type: 'paragraph', content: mentionContent } as any);
    onClose();
  };

  const handleFitTableWidth = () => {
    if (!blockId || !currentBlock || currentBlock.type !== 'table') return;

    const dom = getTableBlockElements(blockId);
    if (!dom) {
      showToast('未找到表格宽度信息');
      return;
    }

    const { tableWrapper, cols } = dom;
    const availableWidth = getTableContentViewportWidth(tableWrapper);
    if (availableWidth <= 0) {
      showToast('表格可用宽度无效');
      return;
    }

    const currentWidths = cols.map((col) => {
      const width = Math.round(col.getBoundingClientRect().width || parseFloat(col.style.width) || 0);
      return width > 0 ? width : Math.max(1, Math.round(availableWidth / cols.length));
    });

    const nextWidths = distributeWidthsToTarget(currentWidths, availableWidth);
    editor.updateBlock(blockId as any, {
      type: 'table',
      content: {
        ...(currentBlock.content as any),
        columnWidths: nextWidths,
      },
    } as any);
    onClose();
  };

  return (
    <div className="drag-handle-menu">
      {isDatabase && (
        <>
          <div className="drag-handle-menu-item" onClick={handleEditDatabaseIcon}>
            <span className="drag-handle-menu-item-icon"><EditIconMenuIcon /></span>
            <span className="drag-handle-menu-item-label">编辑图标</span>
          </div>
          <div className="drag-handle-menu-item" onClick={handleToggleDatabaseLock}>
            <span className="drag-handle-menu-item-icon"><DatabaseLockIcon /></span>
            <span className="drag-handle-menu-item-label">锁定数据库</span>
            <span className={`drag-handle-menu-switch ${isDatabaseLocked ? 'is-active' : ''}`} aria-hidden="true"><span /></span>
          </div>
        </>
      )}

      {/* Convert bookmark to mention */}
      {isBookmark && (
        <div className="drag-handle-menu-item" onClick={handleConvertToMention}>
          <span className="drag-handle-menu-item-icon">
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round"><path d="M10 13a5 5 0 0 0 7.54.54l3-3a5 5 0 0 0-7.07-7.07l-1.72 1.71"/><path d="M14 11a5 5 0 0 0-7.54-.54l-3 3a5 5 0 0 0 7.07 7.07l1.71-1.71"/></svg>
          </span>
          <span className="drag-handle-menu-item-label">转换为提及</span>
        </div>
      )}
      {/* Turn into */}
      {isConvertible && (
        <div
          className="drag-handle-menu-item has-submenu"
          onMouseEnter={() => handleSubmenuEnter('turn-into')}
          onMouseLeave={handleSubmenuLeave}
          onClick={() => setActiveSubmenu(activeSubmenu === 'turn-into' ? null : 'turn-into')}
        >
          <span className="drag-handle-menu-item-icon"><TurnIntoIcon /></span>
          <span className="drag-handle-menu-item-label">转换成</span>
          <span className="drag-handle-menu-item-arrow"><ChevronRightIcon /></span>
          {activeSubmenu === 'turn-into' && (
            <TurnIntoSubmenu onClose={onClose} />
          )}
        </div>
      )}

      {isTable ? (
        <div className="drag-handle-menu-item" onClick={handleFitTableWidth}>
          <span className="drag-handle-menu-item-icon"><FitWidthIcon /></span>
          <span className="drag-handle-menu-item-label">适应宽度</span>
        </div>
      ) : (
        <div
          className="drag-handle-menu-item has-submenu"
          onMouseEnter={() => handleSubmenuEnter('color')}
          onMouseLeave={handleSubmenuLeave}
          onClick={() => setActiveSubmenu(activeSubmenu === 'color' ? null : 'color')}
        >
          <span className="drag-handle-menu-item-icon"><ColorIcon /></span>
          <span className="drag-handle-menu-item-label">颜色</span>
          <span className="drag-handle-menu-item-arrow"><ChevronRightIcon /></span>
          {activeSubmenu === 'color' && (
            <ColorSubmenu onClose={onClose} />
          )}
        </div>
      )}

      <div className="drag-handle-menu-divider" />

      {/* Copy block link */}
      <div className="drag-handle-menu-item" onClick={handleCopyLink}>
        <span className="drag-handle-menu-item-icon"><LinkIcon /></span>
        <span className="drag-handle-menu-item-label">拷贝区块链接</span>
      </div>

      {/* Duplicate */}
      <div className="drag-handle-menu-item" onClick={handleDuplicate}>
        <span className="drag-handle-menu-item-icon"><DuplicateIcon /></span>
        <span className="drag-handle-menu-item-label">创建副本</span>
      </div>

      {canDownloadBlock && (
        <div className="drag-handle-menu-item" onClick={() => void handleDownloadBlock()}>
          <span className="drag-handle-menu-item-icon"><DownloadIcon /></span>
          <span className="drag-handle-menu-item-label">下载</span>
        </div>
      )}

      {linkedPageId && (
        <>
          <div className="drag-handle-menu-item" onClick={() => void handleAddLinkedPageAsTodo(false)}>
            <span className="drag-handle-menu-item-icon"><TodoIcon /></span>
            <span className="drag-handle-menu-item-label">添加为待办</span>
          </div>
          <div className="drag-handle-menu-item" onClick={() => void handleAddLinkedPageAsTodo(true)}>
            <span className="drag-handle-menu-item-icon"><TodayTodoIcon /></span>
            <span className="drag-handle-menu-item-label">添加为今日待办</span>
          </div>
        </>
      )}

      <div className="drag-handle-menu-divider" />

      {/* Delete */}
      <div className="drag-handle-menu-item danger" onClick={handleDelete}>
        <span className="drag-handle-menu-item-icon"><TrashIcon /></span>
        <span className="drag-handle-menu-item-label">删除</span>
      </div>
    </div>
  );
}

// ==================== Export all components ====================
export const blockNoteComponents = {
  FormattingToolbar: {
    Root: ToolbarRoot,
    Button: ToolbarButton,
    Select: ToolbarSelect,
  },
  FilePanel: {
    Root: FilePanelRoot,
    Button: FilePanelButton,
    FileInput: FilePanelInput,
    TabPanel: FilePanelTabPanel,
    TextInput: FormTextInput,
  },
  GridSuggestionMenu: {
    Root: GridSuggestionMenuRoot,
    Item: GridSuggestionMenuItem,
    EmptyItem: GridSuggestionMenuEmptyItem,
    Loader: GridSuggestionMenuLoader,
  },
  LinkToolbar: {
    Root: ToolbarRoot,
    Button: ToolbarButton,
    Select: ToolbarSelect,
  },
  SideMenu: {
    Root: SideMenuRoot,
    Button: SideMenuButton,
  },
  SuggestionMenu: {
    Root: SuggestionMenuRoot,
    Item: SuggestionMenuItem,
    EmptyItem: SuggestionMenuEmptyItem,
    Label: SuggestionMenuLabel,
    Loader: SuggestionMenuLoader,
  },
  TableHandle: {
    Root: TableHandleRoot,
    ExtendButton: TableHandleExtendButton,
  },
  Generic: {
    Badge: {
      Root: ({ text, icon, isSelected, onClick }: any) => (
        <div onClick={onClick} data-selected={isSelected}>
          {icon}{text}
        </div>
      ),
      Group: ({ children }: any) => <div>{children}</div>,
    },
    Form: {
      Root: FormRoot,
      TextInput: FormTextInput,
    },
    Menu: {
      Root: GenericMenuRoot,
      Trigger: GenericMenuTrigger,
      Dropdown: GenericMenuDropdown,
      Divider: GenericMenuDivider,
      Label: GenericMenuLabel,
      Item: GenericMenuItem,
      Button: GenericMenuButton,
    },
    Popover: {
      Root: GenericPopoverRoot,
      Trigger: GenericPopoverTrigger,
      Content: GenericPopoverContent,
    },
    Toolbar: {
      Root: ToolbarRoot,
      Button: ToolbarButton,
      Select: ToolbarSelect,
    },
  },
  Comments: {
    Card: ({ children }: any) => <div>{children}</div>,
    CardSection: ({ children }: any) => <div>{children}</div>,
    ExpandSectionsPrompt: ({ children }: any) => <div>{children}</div>,
    Editor: ({ editor: _editor }: any) => <div />,
    Comment: ({ children }: any) => <div>{children}</div>,
  },
};
