export const PASSWORD_MIN_LENGTH = 12;
// Kept intentionally high to allow passphrases while preventing abuse-sized payloads.
export const PASSWORD_MAX_LENGTH = 4096;

export type PasswordPolicyRule = {
  id: string;
  label: string;
  passed: boolean;
};

export function getPasswordPolicyRules(password: string): PasswordPolicyRule[] {
  return [
    {
      id: 'length-min',
      label: `At least ${PASSWORD_MIN_LENGTH} characters`,
      passed: password.length >= PASSWORD_MIN_LENGTH
    },
    {
      id: 'length-max',
      label: `At most ${PASSWORD_MAX_LENGTH} characters`,
      passed: password.length <= PASSWORD_MAX_LENGTH
    },
    {
      id: 'lower',
      label: 'At least one lowercase letter',
      passed: /[a-z]/.test(password)
    },
    {
      id: 'upper',
      label: 'At least one uppercase letter',
      passed: /[A-Z]/.test(password)
    },
    {
      id: 'number',
      label: 'At least one number',
      passed: /[0-9]/.test(password)
    },
    {
      id: 'symbol',
      label: 'At least one symbol',
      passed: /[^A-Za-z0-9]/.test(password)
    }
  ];
}

export function getFailedPasswordPolicyRules(password: string): PasswordPolicyRule[] {
  return getPasswordPolicyRules(password).filter((rule) => !rule.passed);
}

export function isPasswordPolicyError(message: string | null | undefined): boolean {
  return typeof message === 'string' && message.startsWith('Password must ');
}

export function validatePasswordStrength(password: string): string | null {
  if (password.length < PASSWORD_MIN_LENGTH) {
    return `Password must be at least ${PASSWORD_MIN_LENGTH} characters.`;
  }
  if (password.length > PASSWORD_MAX_LENGTH) {
    return `Password must be at most ${PASSWORD_MAX_LENGTH} characters.`;
  }
  if (!/[a-z]/.test(password)) {
    return 'Password must include a lowercase letter.';
  }
  if (!/[A-Z]/.test(password)) {
    return 'Password must include an uppercase letter.';
  }
  if (!/[0-9]/.test(password)) {
    return 'Password must include a number.';
  }
  if (!/[^A-Za-z0-9]/.test(password)) {
    return 'Password must include a symbol.';
  }
  return null;
}
