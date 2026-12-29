import { useMemo } from 'react';
import {
  BlockNoteSchema,
  defaultBlockSpecs,
  defaultInlineContentSpecs,
} from '@blocknote/core';
import { BlockNoteViewRaw, useCreateBlockNote } from '@blocknote/react';
import '@blocknote/react/style.css';

import { markdownToBlocks } from '../../utils/markdown';
import { MarkBlockSpec } from '../Editor/MarkBlock';
import { ColumnBlockSpec, ColumnListBlockSpec } from '../Editor/ColumnListBlock';
import { InlineCheckboxSpec } from '../Editor/InlineCheckbox';
import type { PublicDatabaseData } from '../../api/publicPages';
import {
  PublicLinkBlockSpec,
  PublicUnavailableBlockSpec,
} from './PublicBlockSpecs';
import {
  PublicDatabaseBlockSpec,
  PublicDatabaseContext,
} from './PublicDatabaseBlock';

interface PublicContentRendererProps {
  content: string;
  resetKey: string;
  databases?: Record<string, PublicDatabaseData>;
}

export default function PublicContentRenderer({
  content,
  resetKey,
  databases = {},
}: PublicContentRendererProps) {
  const schema = useMemo(() => BlockNoteSchema.create({
    blockSpecs: {
      ...defaultBlockSpecs,
      mark: MarkBlockSpec(),
      column_list: ColumnListBlockSpec(),
      column: ColumnBlockSpec(),
      publicLink: PublicLinkBlockSpec(),
      publicUnavailable: PublicUnavailableBlockSpec(),
      publicDatabase: PublicDatabaseBlockSpec(),
    },
    inlineContentSpecs: {
      ...defaultInlineContentSpecs,
      inlineCheckbox: InlineCheckboxSpec,
    },
  }), []);
  const initialContent = useMemo(() => markdownToBlocks(content, true) as any[], [content]);
  const editor = useCreateBlockNote({
    schema,
    initialContent,
    trailingBlock: false,
  }, [resetKey]);

  return (
    <PublicDatabaseContext.Provider value={databases}>
      <div className="public-page-editor">
        <BlockNoteViewRaw
          editor={editor as any}
          editable={false}
          theme="light"
          slashMenu={false}
          sideMenu={false}
          formattingToolbar={false}
          linkToolbar={false}
        />
      </div>
    </PublicDatabaseContext.Provider>
  );
}
