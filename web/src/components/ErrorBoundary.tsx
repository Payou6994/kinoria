import { Component, type ReactNode } from "react";
import { LoadError } from "./EmptyState";

/** An error while drawing a page left it black, without a way out: it is said, with « Réessayer ». */
export class ErrorBoundary extends Component<{ children: ReactNode }, { error?: unknown }> {
  state: { error?: unknown } = {};

  static getDerivedStateFromError(error: unknown) {
    return { error: error ?? new Error() };
  }

  render() {
    if (this.state.error === undefined) return this.props.children;
    return (
      <div className="auth">
        <LoadError kicker="Kinoria" error={this.state.error} onRetry={() => location.reload()} />
      </div>
    );
  }
}
