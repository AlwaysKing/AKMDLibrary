import { createReactBlockSpec } from '@blocknote/react';
import { FileText, Lock, ShieldAlert } from 'lucide-react';
import { Link, useNavigate, useParams } from 'react-router-dom';
import SubpageRow from '../Editor/SubpageRow';

function decodePublicProp(value: string): string {
  if (!value) return '';
  try {
    const normalized = value.replace(/-/g, '+').replace(/_/g, '/');
    const binary = window.atob(normalized.padEnd(Math.ceil(normalized.length / 4) * 4, '='));
    const bytes = Uint8Array.from(binary, (char) => char.charCodeAt(0));
    return new TextDecoder().decode(bytes);
  } catch {
    return '';
  }
}

function PublicLinkComponent({ block }: any) {
  const { accessKey } = useParams<{ accessKey: string }>();
  const navigate = useNavigate();
  const pageId = block.props.pageId || '';
  if (!accessKey || !pageId) return null;

  if (block.props.kind === 'subpage') {
    return (
      <SubpageRow
        icon={decodePublicProp(block.props.icon)}
        title={decodePublicProp(block.props.title) || '未命名页面'}
        pageId={pageId}
        onClick={() => navigate(`/public/${accessKey}/${encodeURIComponent(pageId)}`)}
        titleText="点击打开页面"
      />
    );
  }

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

  if (block.props.kind === 'subpage') {
    return <SubpageRow title="子页面" masked />;
  }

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
      title: { default: '' },
      icon: { default: '' },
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
