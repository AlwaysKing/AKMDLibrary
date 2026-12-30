import { useEffect, useRef, useState } from 'react';
import { Lock } from 'lucide-react';
import PublishedPageIcon from '../PublishedPageIcon';

interface SubpageRowProps {
  icon?: string;
  title: string;
  pageId?: string;
  published?: boolean;
  masked?: boolean;
  onClick?: () => void;
  titleText?: string;
}

export default function SubpageRow({
  icon,
  title,
  pageId,
  published = false,
  masked = false,
  onClick,
  titleText,
}: SubpageRowProps) {
  const wrapperRef = useRef<HTMLDivElement>(null);
  const [stackPos, setStackPos] = useState<'first' | 'middle' | 'last' | null>(null);

  useEffect(() => {
    const outer = wrapperRef.current?.closest('.bn-block-outer');
    const previous = outer?.previousElementSibling;
    const next = outer?.nextElementSibling;
    const previousSubpage = !!previous?.querySelector('[data-subpage-row="true"]');
    const nextSubpage = !!next?.querySelector('[data-subpage-row="true"]');
    if (previousSubpage && nextSubpage) setStackPos('middle');
    else if (!previousSubpage && nextSubpage) setStackPos('first');
    else if (previousSubpage && !nextSubpage) setStackPos('last');
    else setStackPos(null);
  });

  const iconIsImage = !!icon && (icon.startsWith('/') || icon.startsWith('http'));
  const rowContent = (
    <>
      <span className={`flex-shrink-0 flex items-center justify-center ${masked ? 'opacity-30 blur-[1px]' : ''}`} style={{ width: '24px', height: '24px' }}>
        {icon && !masked ? (
          iconIsImage ? (
            <img src={icon} alt="" className="w-[20px] h-[20px] object-contain" />
          ) : (
            <span className="text-[20px] leading-none" style={{ fontFamily: '"Apple Color Emoji", "Segoe UI Emoji", "Segoe UI Symbol"' }}>{icon}</span>
          )
        ) : (
          <svg viewBox="4.12 2.37 11.75 15.25" style={{ width: '19.8px', height: '19.8px', fill: '#91918e', overflow: 'visible', flexShrink: 0 }}>
            <path d="M13.3 14.25a.55.55 0 0 1-.55.55h-5.5a.55.55 0 1 1 0-1.1h5.5a.55.55 0 0 1 .55.55m-.55-1.95a.55.55 0 1 0 0-1.1h-5.5a.55.55 0 0 0 0 1.1z" />
            <path d="M6.25 2.375A2.125 2.125 0 0 0 4.125 4.5v11c0 1.174.951 2.125 2.125 2.125h7.5a2.125 2.125 0 0 0 2.125-2.125V8.121c0-.563-.224-1.104-.622-1.502L11.63 2.997a2.13 2.13 0 0 0-1.502-.622zM5.375 4.5c0-.483.392-.875.875-.875h3.7V6.25A2.05 2.05 0 0 0 12 8.3h2.625v7.2a.875.875 0 0 1-.875.875h-7.5a.875.875 0 0 1-.875-.875zm8.691 2.7H12a.95.95 0 0 1-.95-.95V4.184z" />
          </svg>
        )}
      </span>
      <span
        className={`text-[16px] font-medium text-notion-text ${masked ? 'select-none opacity-25 blur-[2px]' : ''}`}
        style={{ lineHeight: 1.3, borderBottom: masked ? 'none' : '1px solid rgba(55, 53, 47, 0.16)' }}
      >
        {title || '未命名页面'}
      </span>
      {published && !masked && <PublishedPageIcon />}
      {masked && (
        <span className="pointer-events-none absolute inset-0 flex items-center justify-center gap-1.5 bg-white/70 text-sm text-notion-textSecondary backdrop-blur-[1px]">
          <Lock className="h-3.5 w-3.5" strokeWidth={1.7} />
          此子页面未公开
        </span>
      )}
    </>
  );

  return (
    <div
      ref={wrapperRef}
      className="w-full"
      data-stack-pos={stackPos || undefined}
      data-page-id={pageId || undefined}
      data-subpage-row="true"
    >
      <div
        onClick={masked ? undefined : onClick}
        className={`relative flex items-center gap-1 py-0.5 rounded w-full overflow-hidden ${masked ? 'select-none' : onClick ? 'hover:bg-notion-hover cursor-pointer transition-colors' : ''}`}
        style={{ marginLeft: '-2px', marginRight: '-2px', paddingLeft: '2px', paddingRight: '2px' }}
        title={masked ? undefined : titleText}
      >
        {rowContent}
      </div>
    </div>
  );
}
