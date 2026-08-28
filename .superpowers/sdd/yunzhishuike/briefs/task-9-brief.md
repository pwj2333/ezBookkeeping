# Task 9
Implement financial period model in pkg/models. Monthly periods scoped to enterprise/book with Year, Month, StartDate, EndDate, Status open/closed. ValidateDate checks inclusive boundaries. Close only open; Reopen requires allow bool and changes closed to open. CanWrite rejects closed. Register SyncStructs and add tests for boundaries, close/reopen and permission.
