import { toggleStatesApi } from '../../api/toggleStates';

type ToggleEditorContext = {
  spaceSlug: string;
  pageId: string;
};

type PendingSave = {
  context: ToggleEditorContext;
  blockId: string;
  expanded: boolean;
  timer: ReturnType<typeof setTimeout> | null;
  saving: boolean;
};

const SAVE_DELAY = 200;
const RETRY_DELAY = 2000;

const editorContexts = new WeakMap<object, ToggleEditorContext>();
const pageStates = new Map<string, Map<string, boolean>>();
const pendingSaves = new Map<string, PendingSave>();

function pendingKey(pageId: string, blockId: string) {
  return `${pageId}\u0000${blockId}`;
}

function getPageStateMap(pageId: string) {
  let states = pageStates.get(pageId);
  if (!states) {
    states = new Map<string, boolean>();
    pageStates.set(pageId, states);
  }
  return states;
}

export function setToggleEditorContext(editor: object, context: ToggleEditorContext) {
  editorContexts.set(editor, context);
}

export function getToggleExpanded(editor: object, blockId: string): boolean {
  const context = editorContexts.get(editor);
  if (!context) return true;
  return getPageStateMap(context.pageId).get(blockId) ?? true;
}

export async function hydratePageToggleStates(spaceSlug: string, pageId: string): Promise<void> {
  try {
    const states = await toggleStatesApi.list(spaceSlug, pageId);
    const next = new Map<string, boolean>(Object.entries(states));
    for (const pending of pendingSaves.values()) {
      if (pending.context.pageId === pageId) {
        next.set(pending.blockId, pending.expanded);
      }
    }
    pageStates.set(pageId, next);
  } catch (err) {
    console.error('[ToggleState] Failed to load toggle states:', err);
    pageStates.set(pageId, new Map());
  }
}

function scheduleSave(
  context: ToggleEditorContext,
  blockId: string,
  expanded: boolean,
  delay = SAVE_DELAY,
) {
  const key = pendingKey(context.pageId, blockId);
  let pending = pendingSaves.get(key);
  if (!pending) {
    pending = {
      context,
      blockId,
      expanded,
      timer: null,
      saving: false,
    };
    pendingSaves.set(key, pending);
  }

  pending.context = context;
  pending.expanded = expanded;
  if (pending.timer) clearTimeout(pending.timer);
  if (!pending.saving) {
    pending.timer = setTimeout(() => {
      pending!.timer = null;
      void flushPendingSave(key);
    }, delay);
  }
}

async function flushPendingSave(key: string): Promise<void> {
  const pending = pendingSaves.get(key);
  if (!pending || pending.saving) return;

  if (pending.timer) {
    clearTimeout(pending.timer);
    pending.timer = null;
  }

  const sentExpanded = pending.expanded;
  pending.saving = true;
  let needsFollowUp = false;
  let followUpDelay = 0;
  try {
    await toggleStatesApi.update(
      pending.context.spaceSlug,
      pending.context.pageId,
      pending.blockId,
      sentExpanded,
    );
    if (pendingSaves.get(key) !== pending) return;
    if (pending.expanded !== sentExpanded) {
      needsFollowUp = true;
      return;
    }
    pendingSaves.delete(key);
  } catch (err) {
    console.error('[ToggleState] Failed to save toggle state:', err);
    if (pendingSaves.get(key) === pending) {
      const status = (err as any)?.response?.status;
      if (typeof status === 'number' && status >= 400 && status < 500) {
        pendingSaves.delete(key);
      } else {
        needsFollowUp = true;
        followUpDelay = RETRY_DELAY;
      }
    }
  } finally {
    if (pendingSaves.get(key) === pending) {
      pending.saving = false;
      if (needsFollowUp) {
        scheduleSave(pending.context, pending.blockId, pending.expanded, followUpDelay);
      }
    }
  }
}

export function setToggleExpanded(editor: object, blockId: string, expanded: boolean) {
  const context = editorContexts.get(editor);
  if (!context) return;

  const states = getPageStateMap(context.pageId);
  if (states.get(blockId) === expanded) return;
  states.set(blockId, expanded);
  scheduleSave(context, blockId, expanded);
}

export function moveToggleState(editor: object, oldBlockId: string, newBlockId: string) {
  const context = editorContexts.get(editor);
  if (!context || oldBlockId === newBlockId) return;

  const states = getPageStateMap(context.pageId);
  const expanded = states.get(oldBlockId);
  if (expanded === undefined) return;
  states.set(newBlockId, expanded);
  scheduleSave(context, newBlockId, expanded);
}

export async function flushToggleStateSaves(pageId?: string): Promise<void> {
  const keys = Array.from(pendingSaves.entries())
    .filter(([, pending]) => !pageId || pending.context.pageId === pageId)
    .map(([key]) => key);
  await Promise.all(keys.map((key) => flushPendingSave(key)));
}
