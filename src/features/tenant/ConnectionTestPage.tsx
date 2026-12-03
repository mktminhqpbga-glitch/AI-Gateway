import { TenantConnectionTest } from './TenantConnectionTest';
import styles from './TenantPage.module.scss';

export function ConnectionTestPage() {
  return (
    <div className={styles.page}>
      <TenantConnectionTest />
    </div>
  );
}
