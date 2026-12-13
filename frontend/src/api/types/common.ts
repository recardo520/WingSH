export interface Failure {
  code: string;
  message: string;
  details?: Record<string, unknown> | null;
}

export interface Page<T> {
  items: T[];
  next_page_token?: string;
}
