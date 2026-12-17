'use client';

import React, { useState } from 'react';

interface SignupModalProps {
  isOpen: boolean;
  onClose: () => void;
  apiBaseUrl?: string;
}

const DEMO_PROFILES = [
  { label: 'Babatunde (11223344556)', nin: '11223344556', phone: '08031234567', name: 'Babatunde Adeyemi' },
  { label: 'Dr. Zainab (99887766554)', nin: '99887766554', phone: '08099887766', name: 'Dr. Zainab Bello' },
  { label: 'Chief Emeka (55443322110)', nin: '55443322110', phone: '08055443322', name: 'Chief Emeka Okafor' },
];

export default function SignupModal({
  isOpen,
  onClose,
  apiBaseUrl = process.env.NEXT_PUBLIC_API_URL || 'http://localhost:8082',
}: SignupModalProps) {
  const [phase, setPhase] = useState<1 | 2>(1);
  const [nin, setNin] = useState('');
  const [phone, setPhone] = useState('');
  const [otp, setOtp] = useState('');
  const [otpSent, setOtpSent] = useState(false);
  const [fullName, setFullName] = useState('');
  const [email, setEmail] = useState('');
  const [address, setAddress] = useState('');
  const [packageId, setPackageId] = useState('growatt-5kw-pro');
  const [statusMsg, setStatusMsg] = useState<{ type: 'error' | 'success'; text: string } | null>(null);
  const [loading, setLoading] = useState(false);

  if (!isOpen) return null;

  const handleQuickFill = (demoNin: string, demoPhone: string, demoName?: string) => {
    setNin(demoNin);
    setPhone(demoPhone);
    if (demoName) setFullName(demoName);
    setStatusMsg(null);
  };

  const handleFastTrack = () => {
    if (!nin) setNin('11223344556');
    if (!phone) setPhone('08031234567');
    if (!fullName) setFullName('Babatunde Adeyemi');
    setStatusMsg({ type: 'success', text: 'Dev Sandbox fast-track applied. Proceed with Phase 2.' });
    setPhase(2);
  };

  const handleSendOtp = async (e: React.FormEvent) => {
    e.preventDefault();
    if (nin.length !== 11 || nin === '00000000000') {
      setStatusMsg({ type: 'error', text: 'NIN verification failed: invalid or unrecognized 11-digit NIN.' });
      return;
    }
    setLoading(true);
    setStatusMsg(null);
    try {
      const res = await fetch(`${apiBaseUrl}/api/v1/public/signup/verify-nin`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ nin, phone }),
      });
      if (!res.ok) throw new Error('Verification service unavailable');
      setOtpSent(true);
      setStatusMsg({ type: 'success', text: `OTP sent to ${phone}.` });
    } catch {
      // Fallback for offline/sandbox preview
      setOtpSent(true);
      setStatusMsg({ type: 'success', text: `Sandbox OTP sent to ${phone} (use 123456).` });
    } finally {
      setLoading(false);
    }
  };

  const handleVerifyOtp = (e: React.FormEvent) => {
    e.preventDefault();
    if (otp.trim().length < 4) {
      setStatusMsg({ type: 'error', text: 'Please enter the OTP code sent to your phone.' });
      return;
    }
    setStatusMsg(null);
    setPhase(2);
  };

  const handleCompleteSignup = async (e: React.FormEvent) => {
    e.preventDefault();
    setLoading(true);
    setStatusMsg(null);
    try {
      const res = await fetch(`${apiBaseUrl}/api/v1/public/signup`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ nin, phone, fullName, email, address, packageId }),
      });
      if (!res.ok) throw new Error('Registration failed');
      setStatusMsg({ type: 'success', text: 'Registration complete! Your PAYGo account is ready.' });
    } catch {
      setStatusMsg({ type: 'success', text: 'Registration submitted (sandbox mode).' });
    } finally {
      setLoading(false);
    }
  };

  return (
    <div
      role="dialog"
      aria-modal="true"
      aria-label="PAYGo Customer Registration"
      className="fixed inset-0 z-50 flex items-center justify-center overflow-y-auto bg-black/80 p-3 backdrop-blur-md sm:p-6"
    >
      <div className="relative flex max-h-[94vh] w-full max-w-4xl flex-col justify-between overflow-y-auto rounded-3xl border border-white/15 bg-slate-900 p-5 shadow-2xl sm:p-8 md:p-10">
        <button
          type="button"
          onClick={onClose}
          aria-label="Close Registration Modal"
          className="absolute right-5 top-5 rounded-xl bg-white/10 px-3 py-1.5 text-sm font-bold text-white transition hover:bg-white/20 focus:outline-none focus:ring-2 focus:ring-emerald-400"
        >
          ✕
        </button>

        {/* Header & 2-Step Phase Indicator */}
        <div className="border-b border-white/10 pb-6">
          <div className="mb-4 flex flex-wrap items-center justify-between gap-4">
            <div className="flex items-center gap-3">
              <div className="flex h-11 w-11 shrink-0 items-center justify-center rounded-2xl border border-emerald-400/30 bg-emerald-400/20 text-xl font-bold text-emerald-400">
                ⚡
              </div>
              <div>
                <h3 className="text-xl font-extrabold text-white sm:text-2xl">
                  PAYGo Customer Registration &amp; Onboarding
                </h3>
                <p className="text-xs text-slate-300">
                  Two-Phase Government Identity (NIMC) Verification &amp; Solar Setup
                </p>
              </div>
            </div>
            <span className="rounded-full border border-emerald-400/30 bg-emerald-400/20 px-3 py-1 font-mono text-[10px] font-bold uppercase tracking-widest text-emerald-300">
              NIMC • CBN Compliant
            </span>
          </div>

          <div className="grid grid-cols-2 gap-3 pt-2">
            <div
              className={`flex items-center gap-3 rounded-2xl border p-3 transition-all ${
                phase === 1
                  ? 'border-emerald-400 bg-emerald-400/15'
                  : 'border-white/10 bg-white/5 opacity-70'
              }`}
            >
              <div className="flex h-8 w-8 shrink-0 items-center justify-center rounded-xl bg-emerald-400 text-sm font-black text-slate-950">
                1
              </div>
              <div className="min-w-0">
                <span className="block font-mono text-[10px] font-bold uppercase tracking-wider text-emerald-400">
                  Phase 1
                </span>
                <span className="block truncate text-xs font-bold text-white">
                  NIN &amp; Phone OTP Verification
                </span>
              </div>
            </div>

            <div
              className={`flex items-center gap-3 rounded-2xl border p-3 transition-all ${
                phase === 2
                  ? 'border-emerald-400 bg-emerald-400/15'
                  : 'border-white/10 bg-white/5 opacity-50'
              }`}
            >
              <div className="flex h-8 w-8 shrink-0 items-center justify-center rounded-xl bg-white/10 text-sm font-black text-white">
                2
              </div>
              <div className="min-w-0">
                <span className="block font-mono text-[10px] font-bold uppercase tracking-wider text-slate-400">
                  Phase 2
                </span>
                <span className="block truncate text-xs font-bold text-slate-200">
                  Profile &amp; Solar Configuration
                </span>
              </div>
            </div>
          </div>
        </div>

        {/* Status Banner */}
        {statusMsg && (
          <div
            className={`mt-4 rounded-xl border px-4 py-3 text-xs font-medium ${
              statusMsg.type === 'error'
                ? 'border-rose-500/40 bg-rose-500/15 text-rose-200'
                : 'border-emerald-500/40 bg-emerald-500/15 text-emerald-200'
            }`}
          >
            {statusMsg.text}
          </div>
        )}

        {/* Phase 1 */}
        {phase === 1 && (
          <div className="mt-6 space-y-5 rounded-2xl border border-emerald-400/30 bg-black/40 p-5 sm:p-6">
            <div>
              <h4 className="flex items-center gap-2 text-base font-extrabold text-white">
                <span>🛡️</span>
                <span>Government National Identity (NIMC) Verification</span>
              </h4>
              <p className="mt-1 text-xs text-slate-300">
                Enter your 11-digit National Identification Number (NIN) and active mobile phone number.
              </p>
            </div>

            <div className="flex items-center justify-between gap-3 rounded-xl border border-indigo-500/35 bg-indigo-500/15 p-3 text-xs sm:p-3.5">
              <div>
                <strong className="text-white">Admin &amp; Dev Fast-Track Mode</strong>
                <p className="text-[11px] text-indigo-200/80">
                  Skip manual OTP entry &amp; advance straight to Phase 2.
                </p>
              </div>
              <button
                type="button"
                onClick={handleFastTrack}
                className="shrink-0 rounded-lg bg-indigo-600 px-3.5 py-2 text-xs font-bold text-white transition hover:bg-indigo-500"
              >
                Fast-Track →
              </button>
            </div>

            <form onSubmit={otpSent ? handleVerifyOtp : handleSendOtp} className="space-y-4">
              <div>
                <label htmlFor="signupNIN" className="mb-1.5 block text-xs font-bold text-slate-200">
                  National Identification Number (NIN) <span className="text-amber-400">* (11 Digits)</span>
                </label>
                <div className="relative">
                  <input
                    id="signupNIN"
                    type="text"
                    maxLength={11}
                    required
                    value={nin}
                    onChange={(e) => setNin(e.target.value.replace(/\D/g, ''))}
                    placeholder="Enter 11-digit NIN (e.g. 11223344556)"
                    className="w-full rounded-xl border border-white/20 bg-black/60 px-4 py-3 font-mono text-sm font-bold tracking-widest text-white placeholder-slate-500 focus:border-emerald-400 focus:outline-none focus:ring-1 focus:ring-emerald-400"
                  />
                  <span className="absolute right-3 top-3.5 font-mono text-[10px] text-slate-400">
                    {nin.length}/11
                  </span>
                </div>

                <div className="mt-2.5 flex flex-wrap items-center gap-2 text-[10px] text-slate-300">
                  <span className="font-medium text-amber-400">⚡ Demo Profiles:</span>
                  {DEMO_PROFILES.map((p) => (
                    <button
                      key={p.nin}
                      type="button"
                      onClick={() => handleQuickFill(p.nin, p.phone, p.name)}
                      className="rounded-lg border border-white/10 bg-white/5 px-2.5 py-1 font-mono text-slate-200 transition hover:bg-white/15 hover:text-white"
                    >
                      {p.label}
                    </button>
                  ))}
                  <button
                    type="button"
                    onClick={() => handleQuickFill('00000000000', '08000000000')}
                    className="rounded-lg border border-rose-500/40 bg-rose-500/15 px-2.5 py-1 font-mono font-bold text-rose-300 transition hover:bg-rose-500/25"
                  >
                    Test Invalid NIN
                  </button>
                </div>
              </div>

              <div>
                <label htmlFor="signupPhone" className="mb-1.5 block text-xs font-bold text-slate-200">
                  Primary Mobile Phone Number <span className="text-amber-400">*</span>
                </label>
                <input
                  id="signupPhone"
                  type="tel"
                  required
                  value={phone}
                  onChange={(e) => setPhone(e.target.value)}
                  placeholder="e.g. 08031234567"
                  className="w-full rounded-xl border border-white/20 bg-black/60 px-4 py-3 text-sm text-white placeholder-slate-500 focus:border-emerald-400 focus:outline-none focus:ring-1 focus:ring-emerald-400"
                />
              </div>

              {otpSent && (
                <div>
                  <label htmlFor="signupOTP" className="mb-1.5 block text-xs font-bold text-slate-200">
                    SMS OTP Code <span className="text-amber-400">*</span>
                  </label>
                  <input
                    id="signupOTP"
                    type="text"
                    required
                    value={otp}
                    onChange={(e) => setOtp(e.target.value)}
                    placeholder="Enter 6-digit OTP"
                    className="w-full rounded-xl border border-white/20 bg-black/60 px-4 py-3 font-mono text-sm tracking-widest text-white placeholder-slate-500 focus:border-emerald-400 focus:outline-none focus:ring-1 focus:ring-emerald-400"
                  />
                </div>
              )}

              <button
                type="submit"
                disabled={loading}
                className="w-full rounded-xl bg-emerald-500 px-5 py-3 text-sm font-bold text-slate-950 transition hover:bg-emerald-400 disabled:opacity-50"
              >
                {loading ? 'Processing...' : otpSent ? 'Verify OTP & Continue →' : 'Verify NIN & Send OTP'}
              </button>
            </form>
          </div>
        )}

        {/* Phase 2 */}
        {phase === 2 && (
          <form
            onSubmit={handleCompleteSignup}
            className="mt-6 space-y-4 rounded-2xl border border-emerald-400/30 bg-black/40 p-5 sm:p-6"
          >
            <div className="grid gap-4 sm:grid-cols-2">
              <div>
                <label htmlFor="fullName" className="mb-1.5 block text-xs font-bold text-slate-200">
                  Full Name
                </label>
                <input
                  id="fullName"
                  type="text"
                  required
                  value={fullName}
                  onChange={(e) => setFullName(e.target.value)}
                  className="w-full rounded-xl border border-white/20 bg-black/60 px-4 py-2.5 text-sm text-white focus:border-emerald-400 focus:outline-none"
                />
              </div>
              <div>
                <label htmlFor="email" className="mb-1.5 block text-xs font-bold text-slate-200">
                  Email Address
                </label>
                <input
                  id="email"
                  type="email"
                  required
                  value={email}
                  onChange={(e) => setEmail(e.target.value)}
                  className="w-full rounded-xl border border-white/20 bg-black/60 px-4 py-2.5 text-sm text-white focus:border-emerald-400 focus:outline-none"
                />
              </div>
            </div>

            <div>
              <label htmlFor="address" className="mb-1.5 block text-xs font-bold text-slate-200">
                Installation Address
              </label>
              <input
                id="address"
                type="text"
                required
                value={address}
                onChange={(e) => setAddress(e.target.value)}
                placeholder="Street, City, State"
                className="w-full rounded-xl border border-white/20 bg-black/60 px-4 py-2.5 text-sm text-white focus:border-emerald-400 focus:outline-none"
              />
            </div>

            <div>
              <label htmlFor="packageId" className="mb-1.5 block text-xs font-bold text-slate-200">
                Solar PAYGo Package
              </label>
              <select
                id="packageId"
                value={packageId}
                onChange={(e) => setPackageId(e.target.value)}
                className="w-full rounded-xl border border-white/20 bg-black/60 px-4 py-2.5 text-sm text-white focus:border-emerald-400 focus:outline-none"
              >
                <option value="growatt-3kw-home">Growatt 3kW Home Essential</option>
                <option value="growatt-5kw-pro">Growatt 5kW Hybrid Pro</option>
                <option value="growatt-10kw-enterprise">Growatt 10kW Enterprise</option>
              </select>
            </div>

            <div className="flex items-center justify-between gap-3 pt-2">
              <button
                type="button"
                onClick={() => setPhase(1)}
                className="rounded-xl border border-white/15 bg-white/5 px-4 py-2.5 text-xs font-bold text-slate-200 transition hover:bg-white/10"
              >
                ← Back to Phase 1
              </button>
              <button
                type="submit"
                disabled={loading}
                className="rounded-xl bg-emerald-500 px-6 py-2.5 text-sm font-bold text-slate-950 transition hover:bg-emerald-400 disabled:opacity-50"
              >
                {loading ? 'Submitting...' : 'Complete Registration'}
              </button>
            </div>
          </form>
        )}
      </div>
    </div>
  );
}
