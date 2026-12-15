import React from 'react';
import ReactDOM from 'react-dom/client';
import { TooltipProvider } from '@/components/ui/tooltip';
import { installClickRecovery } from '@/lib/clickRecovery';
import { I18nProvider } from '@/lib/i18n';
import App from './App';
import './styles.css';

installClickRecovery();

ReactDOM.createRoot(document.getElementById('root')!).render(
  <React.StrictMode>
    <I18nProvider>
      <TooltipProvider>
        <App />
      </TooltipProvider>
    </I18nProvider>
  </React.StrictMode>
);
