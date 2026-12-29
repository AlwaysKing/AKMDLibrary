import { createContext, useContext, useEffect, useMemo, useRef, useState } from 'react';
import { createReactBlockSpec } from '@blocknote/react';

import type { DatabaseDetail, DatabaseRow } from '../../api/databases';
import type { PublicDatabaseData } from '../../api/publicPages';
import DatabaseRenderer, { ColumnIconGlyph } from '../Editor/database/DatabaseRenderer';
import { parseDatabaseMarkdown } from '../Editor/database/viewConfig';

export const PublicDatabaseContext = createContext<Record<string, PublicDatabaseData>>({});

function PublicDatabaseComponent({ block }: any) {
  const databases = useContext(PublicDatabaseContext);
  const data = databases[block.props.databaseKey || ''];
  const rendererRef = useRef<HTMLDivElement>(null);
  const [activeViewID, setActiveViewID] = useState(data?.default_view_id || '');

  useEffect(() => {
    if (!data?.views.length) return;
    setActiveViewID((current) => {
      if (data.views.some((view) => view.id === current)) return current;
      return data.default_view_id || data.views[0].id;
    });
  }, [data]);

  useEffect(() => {
    rendererRef.current?.querySelectorAll<HTMLElement>('button, input, select, textarea, [role="button"]').forEach((element) => {
      element.inert = true;
      element.tabIndex = -1;
      element.setAttribute('aria-disabled', 'true');
    });
  }, [activeViewID]);

  const rendered = useMemo(() => {
    if (!data) return null;
    const viewData = data.views.find((view) => view.id === activeViewID) || data.views[0];
    if (!viewData) return null;
    const rows: DatabaseRow[] = viewData.rows.map((row) => ({
      uuid: row.id,
      values: row.values,
    }));
    const schema: DatabaseDetail = {
      id: 'public-database',
      name: data.title,
      dir_name: '',
      icon: data.icon,
      description: '',
      created_at: '',
      column_count: viewData.columns.length,
      row_count: rows.length,
      columns: viewData.columns,
    };
    const view = parseDatabaseMarkdown(viewData.view_markdown).views[0];
    return {
      view,
      publicData: { schema, rows },
    };
  }, [activeViewID, data]);

  if (!data || !rendered?.view) return null;

  const showTitle = rendered.view.showSourceTitle !== false;
  const showViewTabs = data.views.length > 1 || !showTitle;
  return (
    <div className="akdb-block-shell public-database-block" contentEditable={false}>
      {showTitle && (
        <div className="akdb-block-header">
          <div className="akdb-block-titlebar">
            {data.icon && (
              <div className="akdb-block-page-icon has-icon">
                <span className="akdb-block-icon">{data.icon}</span>
              </div>
            )}
            <div className={`akdb-block-title ${data.title ? 'has-title' : ''}`}>
              <input
                value={data.title}
                readOnly
                tabIndex={-1}
                aria-label="数据库块名称"
                style={{ width: `${Math.max(data.title.length || 0, 3)}em` }}
              />
            </div>
          </div>
        </div>
      )}

      {showViewTabs && (
        <div className={`akdb-view-row ${!showTitle ? 'is-title-replacement' : ''}`}>
          <div className="akdb-view-tabs" role="tablist" aria-label="公开数据库视图">
            {data.views.map((view) => (
              <button
                key={view.id}
                type="button"
                role="tab"
                aria-selected={view.id === activeViewID}
                className={view.id === activeViewID ? 'is-active' : ''}
                onClick={() => setActiveViewID(view.id)}
              >
                {view.icon && (
                  <span className="akdb-view-tab-icon">
                    <ColumnIconGlyph icon={view.icon} />
                  </span>
                )}
                <span>{view.name || view.type}</span>
              </button>
            ))}
          </div>
        </div>
      )}

      <div ref={rendererRef} className="public-database-readonly">
        <DatabaseRenderer
          spaceSlug=""
          dbId=""
          blockId={block.id}
          view={rendered.view}
          readonly
          columnControls={false}
          temporaryColumnResize
          publicData={rendered.publicData}
        />
      </div>
    </div>
  );
}

export const PublicDatabaseBlockSpec = createReactBlockSpec(
  {
    type: 'publicDatabase',
    propSchema: {
      databaseKey: { default: '' },
    },
    content: 'none',
  },
  { render: PublicDatabaseComponent },
);
