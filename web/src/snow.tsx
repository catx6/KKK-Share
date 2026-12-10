import { useEffect, useRef } from 'react';

interface Flake {
  x: number;
  y: number;
  radius: number;
  speed: number;
  phase: number;
  alpha: number;
}

export function Snow({ dark }: { dark: boolean }) {
  const ref = useRef<HTMLCanvasElement>(null);

  useEffect(() => {
    const canvas = ref.current;
    const context = canvas?.getContext('2d');
    if (!canvas || !context) return;

    const reduced = matchMedia('(prefers-reduced-motion: reduce)');
    const lowPower = navigator.hardwareConcurrency > 0 && navigator.hardwareConcurrency <= 4;
    let width = 0;
    let height = 0;
    let frame = 0;
    let last = 0;
    let flakes: Flake[] = [];

    function resize() {
      if (!canvas || !context) return;
      width = canvas.clientWidth;
      height = canvas.clientHeight;
      const ratio = Math.min(devicePixelRatio || 1, lowPower ? 1 : 1.5);
      canvas.width = Math.round(width * ratio);
      canvas.height = Math.round(height * ratio);
      context.setTransform(ratio, 0, 0, ratio, 0, 0);
      context.fillStyle = dark ? '#e5f7fa' : '#3f7280';
      const count = Math.min(lowPower ? 22 : 66, Math.round(width * height / 14500));
      flakes = Array.from({ length: count }, () => {
        const depth = Math.random();
        return {
          x: Math.random() * width, y: Math.random() * height, radius: .55 + depth * 1.35,
          speed: 15 + depth * 39, phase: Math.random() * Math.PI * 2,
          alpha: (.18 + depth * .44) * (dark ? 1 : .65),
        };
      });
    }

    function tick(now: number) {
      frame = requestAnimationFrame(tick);
      if (!context) return;
      const elapsed = now - last;
      if (elapsed < 1000 / (lowPower ? 24 : 30) - 2) return;
      last = now;
      const dt = Math.min(elapsed / 1000, .05);
      context.clearRect(0, 0, width, height);
      for (const flake of flakes) {
        flake.phase += dt * .9;
        flake.x += (4 + Math.sin(flake.phase) * 11) * dt;
        flake.y += flake.speed * dt;
        if (flake.y > height + 3) {
          flake.y = -3;
          flake.x = Math.random() * width;
        }
        if (flake.x < -3) flake.x = width + 3;
        if (flake.x > width + 3) flake.x = -3;
        context.globalAlpha = flake.alpha;
        context.beginPath();
        context.arc(flake.x, flake.y, flake.radius, 0, 2 * Math.PI);
        context.fill();
      }
    }

    function sync() {
      cancelAnimationFrame(frame);
      context?.clearRect(0, 0, width, height);
      if (!document.hidden && !reduced.matches) {
        last = performance.now();
        frame = requestAnimationFrame(tick);
      }
    }

    const observer = new ResizeObserver(resize);
    observer.observe(canvas);
    reduced.addEventListener('change', sync);
    document.addEventListener('visibilitychange', sync);
    resize();
    sync();
    return () => {
      observer.disconnect();
      reduced.removeEventListener('change', sync);
      document.removeEventListener('visibilitychange', sync);
      cancelAnimationFrame(frame);
    };
  }, [dark]);

  return <canvas ref={ref} className="snow-layer" aria-hidden="true"/>;
}
