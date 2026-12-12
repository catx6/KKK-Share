import { useEffect, useState } from 'react';
import type { FormEvent } from 'react';
import { ArrowUpRight, BadgeCheck, QrCode } from 'lucide-react';
import { api, json } from './api';
import { describeError } from './i18n';
import type { Translate } from './i18n';
import { Countdown, Notice } from './widgets';

interface Account { username: string }
interface Challenge { url: string; expires: string }

export default function AccountPage({ t }: { t: Translate }) {
  const [account, setAccount] = useState<Account>();
  const [challenge, setChallenge] = useState<Challenge>();
  const [username, setUsername] = useState('');
  const [verified, setVerified] = useState('');
  const [qr, setQR] = useState('');
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(true);

  useEffect(() => {
    const controller = new AbortController();
    void api<Account>('/api/account', { signal: controller.signal }).then(setAccount).catch((reason: Error) => {
      if (!controller.signal.aborted && reason.message !== 'not_found') setError(reason.message);
    }).finally(() => { if (!controller.signal.aborted) setBusy(false); });
    return () => controller.abort();
  }, []);

  useEffect(() => {
    if (!challenge || verified) return;
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout>;
    async function check() {
      try {
        const status = await api<{ username: string | null }>('/api/account/challenge', { signal: controller.signal });
        if (controller.signal.aborted) return;
        if (status.username) { setVerified(status.username); return; }
      } catch (reason) {
        if (controller.signal.aborted) return;
        if (reason instanceof Error && (reason.message === 'verification_expired' || reason.message === 'rate')) {
          setError(reason.message);
          setChallenge(undefined);
          return;
        }
      }
      if (challenge && Date.now() >= Date.parse(challenge.expires)) {
        setError('verification_expired');
        setChallenge(undefined);
        return;
      }
      timer = setTimeout(() => void check(), 3000);
    }
    void check();
    return () => { controller.abort(); clearTimeout(timer); };
  }, [challenge, verified]);

  useEffect(() => {
    if (!challenge) return;
    let active = true;
    void import('qrcode').then(({ toDataURL }) => toDataURL(challenge.url, { scale: 8, margin: 4 }))
      .then((source) => { if (active) setQR(source); })
      .catch(() => { if (active) setQR(''); });
    return () => { active = false; };
  }, [challenge]);

  async function begin(event: FormEvent) {
    event.preventDefault();
    setBusy(true);
    setError('');
    setVerified('');
    setQR('');
    try {
      setChallenge(await api<Challenge>('/api/account/challenge', json({ username })));
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : 'network');
    } finally { setBusy(false); }
  }

  async function manage(logout: boolean) {
    setBusy(true);
    setError('');
    try {
      if (logout) {
        await api('/api/account/session', { method: 'DELETE' });
        setAccount(undefined);
      } else {
        setAccount(await api<Account>('/api/account/complete', json({})));
        setChallenge(undefined);
        setVerified('');
      }
    } catch (reason) {
      const code = reason instanceof Error ? reason.message : 'network';
      if (code === 'verification_expired') { setChallenge(undefined); setVerified(''); }
      setError(code);
    } finally { setBusy(false); }
  }

  const notice = <Notice message={error ? describeError(new Error(error), t) : ''}/>;
  if (account) return <section className="panel result-panel account-panel">
    <BadgeCheck aria-hidden="true" size={27}/>
    <h2>@{account.username}</h2>
    <p>{t('Аккаунт Telegram подтверждён.', 'Telegram account verified.')}</p>
    {notice}
    <button className="secondary" disabled={busy} onClick={() => void manage(true)}>{t('Выйти', 'Sign out')}</button>
  </section>;

  if (challenge) return <section className="panel result-panel account-panel">
    <div className="account-title">
      <h2>{verified ? t('Telegram подтверждён', 'Telegram verified') : t('Подтвердите в Telegram', 'Confirm in Telegram')}</h2>
      <Countdown until={challenge.expires} t={t}/>
    </div>
    {verified ? <>
      <p role="status">@{verified}</p>
      <button className="primary" disabled={busy} onClick={() => void manage(false)}>{t('Завершить вход', 'Finish signing in')}</button>
    </> : <>
      <p>{t('Отсканируйте QR-код телефоном или откройте бота на этом устройстве. Нажмите Start и вернитесь сюда.', 'Scan the QR code on your phone or open the bot on this device. Tap Start and return here.')}</p>
      {qr && <div className="qr-card"><img width="220" height="220" alt={t('QR-код для входа в Telegram', 'Telegram sign-in QR code')} src={qr}/></div>}
      <a className="primary" href={challenge.url} target="_blank" rel="noreferrer">{t('Открыть Telegram', 'Open Telegram')}<ArrowUpRight size={17}/></a>
    </>}
    {notice}
    <button type="button" className="inline-button" disabled={busy} onClick={() => { setChallenge(undefined); setVerified(''); setError(''); }}>
      {t('Использовать другой аккаунт', 'Use another account')}
    </button>
  </section>;

  return <form className="panel form-panel account-panel" onSubmit={(event) => void begin(event)}>
    <div className="panel-icon"><QrCode aria-hidden="true" size={22}/></div>
    <p>{t('Вход или регистрация через Telegram. Для обычной передачи аккаунт не нужен.', 'Sign in or register with Telegram. Ordinary transfers work without an account.')}</p>
    <label className="field">{t('Имя пользователя Telegram', 'Telegram username')}
      <input value={username} required maxLength={33} autoComplete="username" autoCapitalize="none" spellCheck={false} onChange={(event) => setUsername(event.target.value)} />
    </label>
    {notice}
    <button className="primary full" disabled={busy}>{t('Получить QR-код', 'Get QR code')}<ArrowUpRight size={17}/></button>
  </form>;
}
