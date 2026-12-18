// Wait 3 hours on Fridays and 90 minutes on other days.
const after = Date.parse(input.after)
const hours = new Date(after).getUTCDay() === 5 ? 3 : 1.5
print(new Date(after + hours * 3600000).toISOString())
