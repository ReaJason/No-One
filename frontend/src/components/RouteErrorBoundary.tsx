import React, { useEffect, useRef } from 'react';
import { RefreshIcon } from '@hugeicons/core-free-icons';

import { ErrorDetailsDisclosure } from '@/components/ErrorDetailsDisclosure';
import { EmptyState, type EmptyAction } from '@/components/empty/EmptyState';
import { useSidebar } from '@/components/ui/sidebar';
import { buildBoundaryAppError } from '@/lib/errors';
import { useI18n } from '@/lib/i18n';

interface BoundaryProps {
  resetKey: string;
  onGoHome?: () => void;
  title: string;
  description: string;
  retryLabel: string;
  reloadLabel: string;
  homeLabel: string;
  children: React.ReactNode;
}

interface BoundaryState {
  error: Error | null;
  errorResetKey: string | null;
}

class RouteErrorBoundaryCore extends React.Component<BoundaryProps, BoundaryState> {
  state: BoundaryState = { error: null, errorResetKey: null };

  static getDerivedStateFromError(error: Error): Partial<BoundaryState> {
    return { error };
  }

  static getDerivedStateFromProps(
    props: BoundaryProps,
    state: BoundaryState
  ): BoundaryState | null {
    if (
      state.error !== null &&
      state.errorResetKey !== null &&
      state.errorResetKey !== props.resetKey
    ) {
      return { error: null, errorResetKey: null };
    }
    if (state.error !== null && state.errorResetKey === null) {
      return { error: state.error, errorResetKey: props.resetKey };
    }
    return null;
  }

  private handleRetry = () => {
    this.setState({ error: null, errorResetKey: null });
  };

  private handleReload = () => {
    window.location.reload();
  };

  render() {
    const { error } = this.state;
    if (!error) return this.props.children;

    const isChunkError =
      /Failed to fetch dynamically imported module|Importing a module script failed|Loading chunk/i.test(
        error.message || ''
      );

    const primaryAction: EmptyAction = isChunkError
      ? {
          label: this.props.reloadLabel,
          onClick: this.handleReload,
          variant: 'primary',
          icon: RefreshIcon,
          testId: 'route-error-reload',
        }
      : {
          label: this.props.retryLabel,
          onClick: this.handleRetry,
          variant: 'primary',
          icon: RefreshIcon,
          testId: 'route-error-retry',
        };

    const actions: readonly [EmptyAction] | readonly [EmptyAction, EmptyAction] = this.props
      .onGoHome
      ? [
          primaryAction,
          {
            label: this.props.homeLabel,
            onClick: () => {
              this.setState({ error: null, errorResetKey: null });
              this.props.onGoHome?.();
            },
            variant: 'secondary',
            testId: 'route-error-home',
          },
        ]
      : [primaryAction];

    const boundaryError = buildBoundaryAppError(error, this.props.title, this.props.description);

    return (
      <EmptyState
        size="page"
        announce="assertive"
        data-testid="route-error-boundary"
        icon={{ name: 'alert', tone: 'accent' }}
        title={this.props.title}
        description={this.props.description}
        actions={actions}
      >
        <ErrorDetailsDisclosure error={boundaryError} className="mt-4 w-full text-left" />
      </EmptyState>
    );
  }
}

export function RouteErrorBoundary({
  resetKey,
  onGoHome,
  homeLabel,
  children,
}: {
  resetKey: string;
  onGoHome?: () => void;
  homeLabel?: string;
  children: React.ReactNode;
}) {
  const { t } = useI18n();
  return (
    <RouteErrorBoundaryCore
      resetKey={resetKey}
      onGoHome={onGoHome}
      title={t('route_error.title')}
      description={t('route_error.desc')}
      retryLabel={t('empty.try_again')}
      reloadLabel={t('route_error.reload')}
      homeLabel={homeLabel ?? t('empty.back_to_hub')}
    >
      {children}
    </RouteErrorBoundaryCore>
  );
}

export function MobileSidebarAutoClose({ watchKey }: { watchKey: string }) {
  const { isMobile, setOpenMobile } = useSidebar();
  const prevKeyRef = useRef(watchKey);

  useEffect(() => {
    if (prevKeyRef.current !== watchKey) {
      prevKeyRef.current = watchKey;
      if (isMobile) {
        setOpenMobile(false);
      }
    }
  }, [watchKey, isMobile, setOpenMobile]);

  return null;
}
