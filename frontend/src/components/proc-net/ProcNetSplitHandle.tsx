import React from 'react';

import { clampSplitRatio } from '@/components/proc-net/procNetState';
import { useI18n } from '@/lib/i18n';

interface SplitDragState {
  pointerId: number;
  target: HTMLDivElement;
}

interface ProcNetSplitHandleProps {
  splitRatio: number;
  splitContainerRef: React.RefObject<HTMLDivElement | null>;
  splitDragRef: React.RefObject<SplitDragState | null>;
  setSplitRatioState: React.Dispatch<React.SetStateAction<number>>;
  endSplitDrag: () => void;
  stepSplitRatio: (delta: number) => void;
}

export const ProcNetSplitHandle: React.FC<ProcNetSplitHandleProps> = ({
  splitRatio,
  splitContainerRef,
  splitDragRef,
  setSplitRatioState,
  endSplitDrag,
  stepSplitRatio,
}) => {
  const { t } = useI18n();

  return (
    <div
      role="separator"
      aria-orientation="vertical"
      aria-label={t('procnet.resize_split')}
      aria-valuemin={30}
      aria-valuemax={70}
      aria-valuenow={splitRatio}
      tabIndex={0}
      data-testid="procnet-split-resize-handle"
      onPointerDown={(ev) => {
        if (splitDragRef.current) return;
        ev.preventDefault();
        ev.currentTarget.setPointerCapture(ev.pointerId);
        splitDragRef.current = {
          pointerId: ev.pointerId,
          target: ev.currentTarget,
        };
      }}
      onPointerMove={(ev) => {
        const active = splitDragRef.current;
        const container = splitContainerRef.current;
        if (!active || ev.pointerId !== active.pointerId || !container) return;
        const rect = container.getBoundingClientRect();
        if (rect.width <= 0) return;
        const nextRatio = ((ev.clientX - rect.left) / rect.width) * 100;
        setSplitRatioState(clampSplitRatio(nextRatio));
      }}
      onPointerUp={endSplitDrag}
      onPointerCancel={endSplitDrag}
      onLostPointerCapture={endSplitDrag}
      onKeyDown={(ev) => {
        if (ev.key === 'ArrowLeft') {
          ev.preventDefault();
          stepSplitRatio(-4);
        } else if (ev.key === 'ArrowRight') {
          ev.preventDefault();
          stepSplitRatio(4);
        }
      }}
      className="group hidden w-3 shrink-0 cursor-col-resize touch-none items-center justify-center focus-visible:outline-none @[960px]:flex"
    >
      <span className="h-10 w-1 rounded-full bg-border transition-colors group-hover:bg-primary/60 group-focus-visible:bg-primary" />
    </div>
  );
};
