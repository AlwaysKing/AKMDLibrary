import { Loader2 } from 'lucide-react';

interface ToggleSwitchProps {
  checked: boolean;
  loading?: boolean;
}

export default function ToggleSwitch({ checked, loading = false }: ToggleSwitchProps) {
  return (
    <div
      className={`w-8 h-4 rounded-full transition-colors relative ${checked ? 'bg-blue-500' : 'bg-gray-300'}`}
      aria-hidden="true"
    >
      {loading ? (
        <Loader2 className="absolute left-2 top-1 h-2.5 w-2.5 animate-spin text-notion-textSecondary" />
      ) : (
        <div className={`absolute top-0.5 w-3 h-3 rounded-full bg-white transition-transform ${checked ? 'translate-x-4' : 'translate-x-0.5'}`} />
      )}
    </div>
  );
}
