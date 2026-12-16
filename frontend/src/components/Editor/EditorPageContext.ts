import type { Page } from '../../api/pages';
import type { EditorAssetIdentity } from '../../utils/editorAssets';

export interface EditorPageNode {
  id: string;
  title: string;
  icon?: string;
  children?: EditorPageNode[];
}

export interface EditorPageContextValue {
  spaceSlug: string;
  currentPageId: string;
  pageTree: EditorPageNode[];
  pagePath: (pageId: string) => string;
  createSubpage: (title: string, parentId: string) => Promise<Page>;
  refreshPageTree: () => Promise<void>;
}

const editorPageContexts = new WeakMap<object, EditorPageContextValue>();
const editorAssetIdentities = new WeakMap<object, EditorAssetIdentity>();

export function setEditorPageContext(editor: object, context: EditorPageContextValue) {
  editorPageContexts.set(editor, context);
}

export function getEditorPageContext(editor: object): EditorPageContextValue | undefined {
  return editorPageContexts.get(editor);
}

export function setEditorAssetIdentity(editor: object, identity: EditorAssetIdentity) {
  editorAssetIdentities.set(editor, identity);
}

export function getEditorAssetIdentity(editor: object): EditorAssetIdentity | undefined {
  return editorAssetIdentities.get(editor);
}
