import { createReactBlockSpec } from '@blocknote/react';
import { FileText, Lock, ShieldAlert } from 'lucide-react';
import { Link, useParams } from 'react-router-dom';

function PublicLinkComponent({ block }: any) {
  const { accessKey } = useParams<{ accessKey: string }>();
  const pageId = block.props.pageId || '';
  if (!accessKey || !pageId) return null;

  return (
    <div className="py-1">
      <Link
        to={`/public/${accessKey}/${encodeURIComponent(pageId)}`}
        className="flex w-full items-center gap-2 rounded-md border border-notion-border bg-white px-3 py-2 text-sm text-notion-text no-underline transition-colors hover:bg-notion-hover"
      >
        <FileText className="h-4 w-4 shrink-0 text-notion-textSecondary" strokeWidth={1.7} />
        <span className="underline decoration-notion-border underline-offset-4">
          {block.props.kind === 'page' ? '查看公开页面' : '打开公开子页面'}
        </span>
      </Link>
    </div>
  );
}

const UNAVAILABLE_LABELS: Record<string, string> = {
  subpage: '此子页面未公开',
  page: '此页面链接未公开',
  content: '此内容暂不支持公开访问',
};

function PublicUnavailableComponent({ block }: any) {
  const label = UNAVAILABLE_LABELS[block.props.kind] || UNAVAILABLE_LABELS.content;
  const Icon = block.props.kind === 'content' ? ShieldAlert : Lock;

  return (
    <div className="my-1 flex select-none items-center gap-2 rounded-md border border-dashed border-notion-border bg-notion-sidebarBg px-3 py-2 text-sm text-notion-textSecondary">
      <Icon className="h-4 w-4 shrink-0" strokeWidth={1.7} />
      <span>{label}</span>
    </div>
  );
}

export const PublicLinkBlockSpec = createReactBlockSpec(
  {
    type: 'publicLink',
    propSchema: {
      pageId: { default: '' },
      kind: { default: 'navigation' },
    },
    content: 'none',
  },
  { render: PublicLinkComponent },
);

export const PublicUnavailableBlockSpec = createReactBlockSpec(
  {
    type: 'publicUnavailable',
    propSchema: {
      kind: { default: 'content' },
    },
    content: 'none',
  },
  { render: PublicUnavailableComponent },
);
