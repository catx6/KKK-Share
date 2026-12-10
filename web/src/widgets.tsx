import { useEffect, useState } from 'react';
import { AlertCircle, Check, Clock3, Copy } from 'lucide-react';
import type { Translate } from './i18n';

export function Notice({ message }: { message: string }) {
  return message ? <p className="notice" role="alert"><AlertCircle size={18}/>{message}</p> : null;
}

export function CopyButton({ value, label, t }: { value: string; label: string; t: Translate }) {
  const [copied, setCopied] = useState(false);
  const [failed, setFailed] = useState(false);
  useEffect(() => {
    if (!copied && !failed) return;
    const timer = setTimeout(() => { setCopied(false); setFailed(false); }, 2000);
    return () => clearTimeout(timer);
  }, [copied, failed]);
  return <button type="button" className="secondary" onClick={async () => {
    try { await navigator.clipboard.writeText(value); setCopied(true); setFailed(false); }
    catch { setFailed(true); }
  }}>{copied ? <Check size={17}/> : <Copy size={17}/>}
    <span aria-live="polite">{copied ? t('Скопировано', 'Copied') : failed ? t('Выделите и скопируйте', 'Select and copy') : label}</span>
  </button>;
}

function remaining(until: string) { return Math.max(0, Math.ceil((Date.parse(until) - Date.now()) / 1000)); }

export function Countdown({ until, t }: { until: string; t: Translate }) {
  const [left, setLeft] = useState(() => remaining(until));
  useEffect(() => {
    setLeft(remaining(until));
    const timer = setInterval(() => setLeft(remaining(until)), 1000);
    return () => clearInterval(timer);
  }, [until]);
  const min = Math.floor(left / 60) % 60;
  const sec = left % 60;
  const time = [Math.floor(left / 3600), min, sec].map((n) => String(n).padStart(2, '0')).join(':');
  return <span className="countdown"><Clock3 size={15}/><span>{left ? time : t('Истёк', 'Expired')}</span></span>;
}

export function saveText(text: string) {
  const url = URL.createObjectURL(new Blob([text], { type: 'text/plain;charset=utf-8' }));
  const link = document.createElement('a');
  link.href = url;
  link.download = 'text.txt';
  link.click();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}
