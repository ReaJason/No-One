import React from 'react';
import ReactDOM from 'react-dom/client';
import { TooltipProvider } from '@/components/ui/tooltip';
import { installClickRecovery } from '@/lib/clickRecovery';
import { installDragGuard } from '@/lib/dragGuard';
import { installFocusScrollGuard } from '@/lib/focusScrollGuard';
import { I18nProvider, preloadInitialLocale } from '@/lib/i18n';
import App from './App';
import './styles.css';

installClickRecovery();
installDragGuard();
installFocusScrollGuard();

async function bootstrap(): Promise<void> {
  await preloadInitialLocale();
  ReactDOM.createRoot(document.getElementById('root')!).render(
    <React.StrictMode>
      <I18nProvider>
        <TooltipProvider>
          <App />
        </TooltipProvider>
      </I18nProvider>
    </React.StrictMode>
  );
}

void bootstrap();
