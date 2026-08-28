# Task 7
Implement expense approval workflow in pkg/models, reusing ExpenseDocument and auth.Authorize.
Requirements: states draft, submitted, rejected, approved, posted, voided; methods for Submit, Approve, Reject(reason), Resubmit, Void with legal transition checks; reject requires non-empty reason; creator cannot approve by default, optional allowSelfApprove bool; approval records reviewer and timestamp; voided cannot resubmit; approved cannot return draft. Add focused unit tests.
