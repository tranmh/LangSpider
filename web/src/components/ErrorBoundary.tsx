import { Component, type ReactNode } from "react";

/** Instead of a blank page, for example when a part of the page is gone because the server has a newer build. */
export class ErrorBoundary extends Component<{ children: ReactNode }, { error?: Error }> {
  state: { error?: Error } = {};

  static getDerivedStateFromError(error: Error) {
    return { error };
  }

  render() {
    if (!this.state.error) return this.props.children;
    return (
      <div className="message" role="alert">
        <h2>Something went wrong</h2>
        <p>{this.state.error.message}</p>
        <button className="button button-primary" onClick={() => location.reload()}>
          Reload the page
        </button>
      </div>
    );
  }
}
