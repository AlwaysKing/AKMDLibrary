import { Globe2 } from 'lucide-react';

interface PublishedPageIconProps {
  className?: string;
}

export default function PublishedPageIcon({ className = '' }: PublishedPageIconProps) {
  return (
    <span
      className={`inline-flex shrink-0 items-center ${className}`}
      title="已公开发布"
      aria-label="已公开发布"
    >
      <Globe2 className="h-3.5 w-3.5 text-blue-500" strokeWidth={1.9} />
    </span>
  );
}
