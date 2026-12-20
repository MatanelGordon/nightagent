// Wait 3 hours on Fridays and 90 minutes on other days.
const after = Date.parse(process.env.AFTER)
const hours = new Date(after).getDay() === 5 ? 3 : 1.5
console.log(new Date(after + hours * 3600000).toISOString())
